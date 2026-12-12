package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"testing"
	"time"
)

func read(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestCorpus(t *testing.T) {
	cases, answers := corpus()
	for path, rows := range map[string]any{"cases.json": cases, "answers.json": answers} {
		encoded, err := json.MarshalIndent(rows, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(read(t, path), append(encoded, '\n')) {
			t.Errorf("%s differs from generator", path)
		}
	}
	if len(cases) != 200 || len(answers) != 200 {
		t.Fatal("expected 200 cases and answers")
	}
	for i, c := range cases {
		id := fmt.Sprintf("SYN-%03d", i+1)
		if c.ID != id || !c.Synthetic {
			t.Fatalf("invalid case %d", i)
		}
		expected := answer{id, true, "ineligible", "ineligible", "unchanged"}
		switch {
		case c.Prior:
			expected.Old, expected.New = "eligible", "eligible"
		case c.DOB == nil:
			expected.New, expected.Group = "unknown", "unclear"
		case *c.DOB <= "1954-10-29":
			expected.New, expected.Group = "eligible", "newly_eligible"
		}
		if c.DOB != nil {
			if _, err := time.Parse(time.DateOnly, *c.DOB); err != nil {
				t.Fatal(err)
			}
		}
		if answers[i] != expected {
			t.Errorf("%s got %+v, want %+v", id, answers[i], expected)
		}
	}
}

func TestEvidence(t *testing.T) {
	var evidence struct {
		Date      string `json:"evaluation_date"`
		Expansion struct {
			File   string `json:"excerpt_file"`
			Digest string `json:"excerpt_sha256"`
		} `json:"expansion"`
	}
	if err := json.Unmarshal(read(t, "../policy/evidence.json"), &evidence); err != nil {
		t.Fatal(err)
	}
	if evidence.Date != "2024-10-29" {
		t.Fatal("unexpected evaluation date")
	}
	excerpt := read(t, "../policy/"+evidence.Expansion.File)
	if fmt.Sprintf("%x", sha256.Sum256(excerpt)) != evidence.Expansion.Digest {
		t.Fatal("official excerpt digest mismatch")
	}
}

func TestDocumentedBoundaries(t *testing.T) {
	cases, _ := corpus()
	for i, date := range []string{"1954-10-30", "1954-10-29", "", "1954-10-28"} {
		for j, c := range cases[2*i : 2*i+2] {
			if c.Prior != (j == 1) || (c.DOB == nil) != (date == "") || (c.DOB != nil && *c.DOB != date) {
				t.Errorf("%s must have DOB %q and prior %t", c.ID, date, j == 1)
			}
		}
	}
}
