// Command cases builds the demonstration cohort without importing Ripple.
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"time"
)

type household struct {
	ID        string  `json:"id"`
	Synthetic bool    `json:"synthetic"`
	DOB       *string `json:"date_of_birth"`
	Prior     bool    `json:"previously_eligible"`
}

type answer struct {
	ID        string `json:"id"`
	Synthetic bool   `json:"synthetic"`
	Old       string `json:"old"`
	New       string `json:"new"`
	Group     string `json:"group"`
}

// Hand-labelled pairs, one for each prior result, on 2024-10-29.
// Construct dates within each cohort so labels never depend on age code.
func corpus() ([]household, []answer) {
	var cases []household
	var answers []answer
	pair := func(dob *string, newVerdict, group string) {
		id := fmt.Sprintf("SYN-%03d", len(cases)+1)
		cases = append(cases, household{id, true, dob, false})
		answers = append(answers, answer{id, true, "ineligible", newVerdict, group})
		id = fmt.Sprintf("SYN-%03d", len(cases)+1)
		cases = append(cases, household{id, true, dob, true})
		answers = append(answers, answer{id, true, "eligible", "eligible", "unchanged"})
	}
	birthday := time.Date(1954, 10, 29, 0, 0, 0, 0, time.UTC)
	date := func(days int) *string {
		s := birthday.AddDate(0, 0, days).Format(time.DateOnly)
		return &s
	}
	pair(date(1), "ineligible", "unchanged")
	pair(date(0), "eligible", "newly_eligible")
	pair(nil, "unknown", "unclear")
	pair(date(-1), "eligible", "newly_eligible")
	for i := 1; i <= 48; i++ {
		pair(date(239*i), "ineligible", "unchanged")
		pair(date(-137*i), "eligible", "newly_eligible")
	}
	return cases, answers
}

func write(path string, rows any) {
	data, err := json.MarshalIndent(rows, "", "  ")
	if err != nil {
		panic(err)
	}
	if err := os.WriteFile(path, append(data, '\n'), 0644); err != nil {
		panic(err)
	}
}

func main() {
	cases, answers := corpus()
	write("cases.json", cases)
	write("answers.json", answers)
}
