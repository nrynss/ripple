// Command ireland builds the Irish demonstration cohort without importing Ripple.
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"time"
)

type child struct {
	ID        string  `json:"id"`
	Synthetic bool    `json:"synthetic"`
	DOB       *string `json:"date_of_birth"`
	// Registered for the under-six card at some point. It may have ended.
	Card bool `json:"under_six_card"`
	// Has free GP care another way, for example through a medical card.
	OtherRoute bool `json:"other_route"`
}

type answer struct {
	ID        string `json:"id"`
	Synthetic bool   `json:"synthetic"`
	Old       string `json:"old"`
	New       string `json:"new"`
	Group     string `json:"group"`
	// What the family must do about a card, separate from eligibility.
	FollowUp string `json:"follow_up"`
}

// label is written by hand for each cohort. Follow-up has one value for a child
// who never registered and one for a child with an under-six card.
type label struct{ old, new, group, unregistered, registered string }

var (
	underSix = label{"eligible", "eligible", "unchanged", "register", "none"}
	// Sixth birthday from 1 July to 11 August 2023.
	extended = label{"ineligible", "eligible", "newly_eligible", "register", "extended"}
	// Sixth birthday before 1 July 2023, and not yet eight.
	underEight = label{"ineligible", "eligible", "newly_eligible", "register", "register"}
	eightPlus  = label{"ineligible", "ineligible", "unchanged", "none", "none"}
	noDate     = label{"unknown", "unknown", "unclear", "unclear", "unclear"}
)

// corpus is labelled for 2023-08-11. Dates are placed inside each cohort, so
// labels never depend on age code.
func corpus() ([]child, []answer) {
	var cases []child
	var answers []answer
	add := func(dob string, card, other bool, old, new, group, followUp string) {
		id := fmt.Sprintf("SYN-IE-%03d", len(cases)+1)
		var date *string
		if dob != "" {
			date = &dob
		}
		cases = append(cases, child{id, true, date, card, other})
		answers = append(answers, answer{id, true, old, new, group, followUp})
	}
	pair := func(dob string, l label) {
		add(dob, false, false, l.old, l.new, l.group, l.unregistered)
		add(dob, true, false, l.old, l.new, l.group, l.registered)
	}
	for _, edge := range []struct {
		dob string
		label
	}{
		{"2018-08-11", underSix},   // fifth birthday
		{"2017-08-12", underSix},   // six tomorrow
		{"2017-08-11", extended},   // sixth birthday
		{"2017-08-10", extended},   // six yesterday
		{"2017-07-02", extended},   // six on 2 July
		{"2017-07-01", extended},   // six on 1 July, by assumption
		{"2017-06-30", underEight}, // six on 30 June
		{"2016-08-11", underEight}, // seventh birthday
		{"2015-08-12", underEight}, // eight tomorrow
		{"2015-08-11", eightPlus},  // eighth birthday
		{"2015-08-10", eightPlus},  // eight yesterday
		{"", noDate},
	} {
		pair(edge.dob, edge.label)
		add(edge.dob, false, true, "eligible", "eligible", "unchanged", "none")
	}
	fill := func(from string, step, count int, l label) {
		start, err := time.Parse(time.DateOnly, from)
		if err != nil {
			panic(err)
		}
		for i := 1; i <= count; i++ {
			pair(start.AddDate(0, 0, step*i).Format(time.DateOnly), l)
		}
	}
	fill("2017-08-12", 101, 20, underSix)
	fill("2017-07-02", 3, 12, extended)
	fill("2017-06-30", -22, 30, underEight)
	// The last child here was still under six when the card began in July 2015.
	fill("2015-08-10", -103, 19, eightPlus)
	// Another route decides both answers, whatever happens to the card.
	add("2017-08-11", true, true, "eligible", "eligible", "unchanged", "none")
	add("2017-06-30", true, true, "eligible", "eligible", "unchanged", "none")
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
