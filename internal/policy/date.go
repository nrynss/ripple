package policy

import "time"

// ageOn counts completed birthdays on two validated civil dates. A leap-day
// birthday reaches its next year on March 1 in a non-leap year.
func ageOn(birth, on string) int {
	b, _ := time.Parse(time.DateOnly, birth)
	d, _ := time.Parse(time.DateOnly, on)
	years := d.Year() - b.Year()
	if d.Month() < b.Month() || d.Month() == b.Month() && d.Day() < b.Day() {
		years--
	}
	return years
}
