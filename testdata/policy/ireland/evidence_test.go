package ireland

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/html"
)

type citation struct {
	ID       string `json:"id"`
	Supports string `json:"supports"`
	Source   string `json:"source"`
	Location string `json:"location"`
	Excerpt  string `json:"excerpt"`
}

type version struct {
	Clause    string     `json:"clause_id"`
	AgeUnder  int        `json:"age_under"`
	Effective string     `json:"effective_date"`
	Published string     `json:"published_on"`
	Citations []citation `json:"citations"`
}

type source struct {
	ID        string  `json:"id"`
	Title     string  `json:"title"`
	Issuer    string  `json:"issuer"`
	Publisher string  `json:"publisher"`
	URL       string  `json:"url"`
	Dated     *string `json:"dated"`
	File      string  `json:"file"`
	Digest    string  `json:"sha256"`
	// A PDF also has the output of "pdftotext -layout", because the standard
	// library cannot extract it.
	TextFile   string `json:"text_file"`
	TextDigest string `json:"text_sha256"`
}

type registry struct {
	Retrieved   string     `json:"retrieved_on"`
	Versions    []version  `json:"versions"`
	Context     []citation `json:"context"`
	Sources     []source   `json:"sources"`
	Assumptions []struct {
		ID          string `json:"id"`
		Kind        string `json:"kind"`
		Description string `json:"description"`
	} `json:"assumptions"`
}

func read(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func load(t *testing.T) registry {
	t.Helper()
	var r registry
	if err := json.Unmarshal(read(t, "evidence.json"), &r); err != nil {
		t.Fatal(err)
	}
	return r
}

func checkDate(t *testing.T, date string) {
	t.Helper()
	if _, err := time.Parse(time.DateOnly, date); err != nil {
		t.Error(err)
	}
}

func collapse(s string) string { return strings.Join(strings.Fields(s), " ") }

// text returns the readable text of an HTML page with whitespace collapsed.
func text(t *testing.T, page []byte) string {
	t.Helper()
	root, err := html.Parse(bytes.NewReader(page))
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	for n := range root.Descendants() {
		if n.Type != html.TextNode || (n.Parent.Data == "script" || n.Parent.Data == "style") {
			continue
		}
		b.WriteString(n.Data)
	}
	return collapse(b.String())
}

func TestSources(t *testing.T) {
	r := load(t)
	checkDate(t, r.Retrieved)
	hosts := []string{"www.irishstatutebook.ie", "www2.hse.ie", "assets.hse.ie", "www.gov.ie"}
	listed := map[string]bool{".gitattributes": true, "evidence.json": true, "evidence_test.go": true}
	ids := map[string]bool{}
	for _, s := range r.Sources {
		if ids[s.ID] || listed[s.File] {
			t.Errorf("%s: duplicate source or file", s.ID)
		}
		ids[s.ID], listed[s.File] = true, true
		if s.ID == "" || s.Title == "" || s.Issuer == "" || s.Publisher == "" {
			t.Errorf("%s: incomplete source", s.ID)
		}
		u, err := url.Parse(s.URL)
		if err != nil || u.Scheme != "https" || !slices.Contains(hosts, u.Host) {
			t.Errorf("%s: URL %q is not an approved official URL", s.ID, s.URL)
		}
		if s.Dated != nil {
			checkDate(t, *s.Dated)
		}
		if got := fmt.Sprintf("%x", sha256.Sum256(read(t, s.File))); got != s.Digest {
			t.Errorf("%s: digest %s, want %s", s.ID, got, s.Digest)
		}
		if strings.HasSuffix(s.File, ".pdf") != (s.TextFile != "") {
			t.Errorf("%s: exactly the PDF sources need a text file", s.ID)
		}
		if s.TextFile != "" {
			listed[s.TextFile] = true
			if got := fmt.Sprintf("%x", sha256.Sum256(read(t, s.TextFile))); got != s.TextDigest {
				t.Errorf("%s: text digest %s, want %s", s.ID, got, s.TextDigest)
			}
		}
	}
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if !listed[e.Name()] {
			t.Errorf("unregistered file %s", e.Name())
		}
	}
}

func TestCitations(t *testing.T) {
	r := load(t)
	files := map[string]source{}
	for _, s := range r.Sources {
		files[s.ID] = s
	}
	all := slices.Clone(r.Context)
	for _, v := range r.Versions {
		all = append(all, v.Citations...)
	}
	cited := map[string]bool{}
	for _, c := range all {
		s, ok := files[c.Source]
		if !ok || c.Location == "" || c.Excerpt == "" || len(c.Excerpt) > 300 {
			t.Errorf("invalid citation %+v", c)
			continue
		}
		cited[c.Source] = true
		var page string
		if s.TextFile != "" {
			page = collapse(string(read(t, s.TextFile)))
		} else {
			page = text(t, read(t, s.File))
		}
		if !strings.Contains(page, collapse(c.Excerpt)) {
			t.Errorf("%s does not contain %q", s.File, c.Excerpt)
		}
	}
	for id := range files {
		if !cited[id] {
			t.Errorf("source %s is never cited", id)
		}
	}
}

func TestVersions(t *testing.T) {
	r := load(t)
	// Each entry gives the wording that the cited passage must carry.
	want := []struct {
		clause, effective, published string
		age                          int
		passages                     map[string]string
	}{
		{"baseline", "2015-07-01", "2015-06-26", 6, map[string]string{
			"rule": "has not attained the age of six years", "effective_date": "1 July 2015", "published_on": "26th June, 2015"}},
		{"expansion", "2023-08-11", "2023-08-11", 8, map[string]string{
			"rule": "“eight years” for “six years”", "effective_date": "11th day of August 2023", "published_on": "11th August, 2023"}},
	}
	if len(r.Versions) != len(want) {
		t.Fatalf("got %d versions", len(r.Versions))
	}
	for i, w := range want {
		v := r.Versions[i]
		if v.Clause != w.clause || v.Effective != w.effective || v.Published != w.published || v.AgeUnder != w.age {
			t.Errorf("unexpected version %+v", v)
		}
		found := map[string]bool{}
		for _, c := range v.Citations {
			if phrase, ok := w.passages[c.Supports]; ok && strings.Contains(c.Excerpt, phrase) {
				found[c.Supports] = true
			}
		}
		if len(found) != len(w.passages) {
			t.Errorf("%s: passages found only for %v", v.Clause, found)
		}
	}
}

func TestSourceNote(t *testing.T) {
	r := load(t)
	note := string(read(t, "../../../docs/sources-ireland.md"))
	for _, s := range r.Sources {
		if !strings.Contains(note, "("+s.URL+")") {
			t.Errorf("source note does not link %s", s.ID)
		}
	}
	if len(r.Assumptions) == 0 {
		t.Fatal("no assumptions listed")
	}
	for _, a := range r.Assumptions {
		if a.ID == "" || a.Kind != "synthetic_assumption" || a.Description == "" {
			t.Errorf("unlabelled assumption %+v", a)
		}
	}
}

// Irish personal numbers are seven digits and one or two letters. The only
// addresses allowed are the public service mailboxes printed on the HSE page.
func TestNoPersonalData(t *testing.T) {
	number := regexp.MustCompile(`\b\d{7}[A-W][A-IW]?\b`)
	address := regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}`)
	public := []string{"cis@welfare.ie", "nmcu.cod@hse.ie", "pcrs.applications@hse.ie"}
	for _, s := range load(t).Sources {
		for _, file := range []string{s.File, s.TextFile} {
			if file == "" {
				continue
			}
			data := read(t, file)
			if m := number.Find(data); m != nil {
				t.Errorf("%s contains %q, shaped like a PPS number", file, m)
			}
			for _, m := range address.FindAllString(string(data), -1) {
				if !slices.Contains(public, m) {
					t.Errorf("%s contains address %q", file, m)
				}
			}
		}
	}
}
