package scheme

import (
	"fmt"
	"io/fs"
	"strconv"
	"time"

	"github.com/nrynss/ripple/internal/agent"
	"github.com/nrynss/ripple/internal/documents"
	"github.com/nrynss/ripple/internal/monitor"
	"github.com/nrynss/ripple/internal/policy"
)

// Ireland is the stable ID of the Irish GP Visit Card (children) scheme.
const Ireland = "ireland"

type ireland struct{}

const (
	irishExcerpt       = "testdata/policy/ireland/doh-release-2023.txt"
	irishExcerptSHA256 = "5d87d184431599270711ef4805689ef1e76dfe9498fb096bf5e277e7505ac3b2"
)

func (ireland) Source() monitor.Source { return monitor.Irish }

// The HSE under-8s page is the one link the guidance offers families. The
// label says where it goes and that it opens in a new tab.
const (
	hseUnder8URL   = "https://www2.hse.ie/services/schemes-allowances/gp-visit-cards/under-8s/"
	hseUnder8Label = "HSE: GP visit cards for children under 8 (opens in new tab)"
)

// Guidance implements GuidanceAdapter for the #65 follow-up rule in
// docs/sources-ireland.md, in clear English (en-IE). It never guesses:
// facts that are missing or malformed yield "unclear", never register or
// extended. Registration advice is only given where the documented
// extension does not apply.
//
// Consulted-facts order (short-circuits are part of the contract):
//
//  1. other_route: missing or non-boolean -> unclear; true -> none
//     (date_of_birth, under_six_card and the evaluation date are not
//     consulted).
//  2. date_of_birth: missing, malformed, or after the evaluation date
//     -> unclear (a malformed evaluation date also yields unclear).
//  3. age >= 8 at the evaluation date -> none (under_six_card is not
//     consulted).
//  4. under_six_card: missing or non-boolean where consulted (age < 8)
//     -> unclear.
//  5. age < 6: card -> none, no card -> register. Ages 6-7: card and
//     turned 6 on/after 2023-07-01 -> extended, otherwise register.
func (ireland) Guidance(facts map[string]any, evaluationDate string) (Guidance, bool) {
	unclear := Guidance{
		FollowUp: "unclear",
		Title:    "Registration guidance is unclear",
		Body: "The available case facts are missing or cannot be read, so we cannot tell whether this family needs registration " +
			"or their card continues automatically. A caseworker should confirm the facts.",
	}
	other, ok := facts["other_route"].(bool)
	if !ok {
		return unclear, true
	}
	if other {
		return Guidance{
			FollowUp: "none",
			Title:    "Covered another way — no follow-up needed",
			Body: "This child is already covered another way, for example through a medical card, so the family does not need to register " +
				"for a GP visit card for this change. If the other coverage is not clear, check the record with the caseworker.",
		}, true
	}
	dobText, ok := facts["date_of_birth"].(string)
	if !ok || dobText == "" {
		return unclear, true
	}
	dob, ok := parseCivil(dobText)
	if !ok {
		return unclear, true
	}
	evalOn, ok := parseCivil(evaluationDate)
	if !ok {
		return unclear, true
	}
	if evalOn.before(dob) {
		return unclear, true
	}
	age := completedYears(dob, evalOn)
	if age >= 8 {
		return Guidance{
			FollowUp: "none",
			Title:    "This change does not apply — child is 8 or older",
			Body: fmt.Sprintf("On %s the child is 8 or older, so this under-8s change does not apply and no registration is needed for this card. "+
				"Separate GP visit card routes exist for older ages, but they are not part of this change.", evalOn.String()),
		}, true
	}
	card, ok := facts["under_six_card"].(bool)
	if !ok {
		return unclear, true
	}
	const registration = " Registration needs the parent's PPS number, the child's PPS number and the GP's name."
	register := func(body string) Guidance {
		return Guidance{FollowUp: "register", Title: "Family needs to register for a GP visit card",
			Body: body + registration, Link: hseUnder8URL, LinkLabel: hseUnder8Label}
	}
	if age < 6 {
		if card {
			return Guidance{
				FollowUp: "none",
				Title:    "GP visit card already current — no follow-up needed",
				Body: "This child is under 6 and already has an under-six GP visit card, so the card is current and the family does not need to " +
					"register again for this change.",
			}, true
		}
		return register("This child is under 6 and eligible for free GP care, but has no under-six GP visit card. " +
			"The family needs to be registered for a GP visit card."), true
	}
	// Ages 6 and 7. The cut-over is the sixth birthday: children who turned
	// 6 on or after 1 July 2023 have their existing card extended
	// automatically; a card held by a child who turned 6 before that date
	// ends on the sixth birthday.
	turned6 := civilDate{y: dob.y + 6, m: dob.m, d: dob.d}
	if card && !turned6.before(civilDate{y: 2023, m: 7, d: 1}) {
		return Guidance{
			FollowUp: "extended",
			Title:    "Existing GP visit card extended automatically",
			Body: "This child turned 6 on or after 1 July 2023 and already has an under-six GP visit card, so the HSE will have the existing " +
				"card extended automatically until the child's 8th birthday. The family does not need to register for this change.",
			Link: hseUnder8URL, LinkLabel: hseUnder8Label,
		}, true
	}
	if card {
		return register("This child turned 6 before 1 July 2023 and has an under-six GP visit card, so the existing card ended on the sixth " +
			"birthday. The family needs to be registered for an under-8s GP visit card."), true
	}
	return register("This child is 6 or 7 and has no GP visit card. The family needs to be registered for an under-8s GP visit card."), true
}

type civilDate struct{ y, m, d int }

var civilMonths = [...]string{"January", "February", "March", "April", "May", "June", "July", "August", "September", "October", "November", "December"}

// String formats a civil date as en-IE prose, e.g. "1 July 2023", with no
// timezone involved.
func (c civilDate) String() string { return fmt.Sprintf("%d %s %d", c.d, civilMonths[c.m-1], c.y) }

func (c civilDate) before(o civilDate) bool {
	if c.y != o.y {
		return c.y < o.y
	}
	if c.m != o.m {
		return c.m < o.m
	}
	return c.d < o.d
}

func parseCivil(s string) (civilDate, bool) {
	if len(s) != 10 || s[4] != '-' || s[7] != '-' {
		return civilDate{}, false
	}
	// Digit-only segments: strconv.Atoi would otherwise accept signs
	// such as "+8" or "-1".
	for _, i := range []int{0, 1, 2, 3, 5, 6, 8, 9} {
		if s[i] < '0' || s[i] > '9' {
			return civilDate{}, false
		}
	}
	y, e1 := strconv.Atoi(s[:4])
	m, e2 := strconv.Atoi(s[5:7])
	d, e3 := strconv.Atoi(s[8:])
	if e1 != nil || e2 != nil || e3 != nil || y <= 0 || m < 1 || m > 12 || d < 1 || d > daysInMonth(y, m) {
		return civilDate{}, false
	}
	return civilDate{y, m, d}, true
}

func daysInMonth(y, m int) int {
	switch m {
	case 4, 6, 9, 11:
		return 30
	case 2:
		if y%4 == 0 && (y%100 != 0 || y%400 == 0) {
			return 29
		}
		return 28
	}
	return 31
}

// completedYears is the child's age on evalOn: a child stops being under an
// age on that birthday.
func completedYears(dob, evalOn civilDate) int {
	age := evalOn.y - dob.y
	if evalOn.m < dob.m || (evalOn.m == dob.m && evalOn.d < dob.d) {
		age--
	}
	return age
}

func (ireland) Instructions(baseline policy.Policy, fields map[string]string) agent.Instructions {
	return agent.Instructions{
		Programme: "Irish GP Visit Card",
		Topic:     "expanding free GP visit cards for children in Ireland",
		// See docs/sources-ireland.md for the synthetic population and
		// the separate registration question. Supply no amendment answer.
		Scope:    `Assess age-based eligibility for free GP care for children already ordinarily resident in Ireland. age_on_date is completed years. other_route is established coverage through a medical card or another route, preserved independently of age. Distinguish a statistical count excluding existing beneficiaries from any exclusion from entitlement. under_six_card records prior registration. Registration steps, automatic extensions and their dates concern follow-up, not the age test. A separate income-based expansion has its own dates and is outside this amendment. Reject any additional eligibility condition for this age-based expansion that the rule cannot express.`,
		Fields:   fields,
		Baseline: baseline,
		Source:   monitor.Irish,
		Recorded: map[string]agent.Recorded{irishExcerptSHA256: {
			Location: " — opening announcement, first body paragraph", Date: "2023-08-11",
			// This count omits children the baseline covers via other_route.
			ReviewedExclusion: `This year, as per Census 2022 results, there are
approximately 277,000 children in Ireland eligible for free
GP care under the Under 6s GP Visit Card scheme, this
excludes children who hold a medical card.`,
		}},
	}
}

func (ireland) Recording(files fs.FS) (Recording, error) {
	source, err := fs.ReadFile(files, irishExcerpt)
	if err != nil {
		return Recording{}, err
	}
	if documents.Digest(source) != irishExcerptSHA256 {
		return Recording{}, fs.ErrInvalid
	}
	rule, err := fs.ReadFile(files, "schemes/ireland/new-policy.json")
	if err != nil {
		return Recording{}, err
	}
	clock := func() time.Time { return time.Date(2023, 8, 12, 0, 0, 0, 0, time.UTC) }
	return Recording{Source: source, Rule: rule, Transport: monitor.IrishReplay(source, clock), Clock: clock}, nil
}
