package medplan

import (
	"regexp"
	"strconv"
	"strings"
)

// Reading the dosage and duration doctors write on Bangladeshi prescriptions.

// Slots are the times of day a medicine is taken, in order.
var Slots = [3]string{"morning", "noon", "night"}

var bnDigits = strings.NewReplacer("০", "0", "১", "1", "২", "2", "৩", "3", "৪", "4", "৫", "5", "৬", "6", "৭", "7", "৮", "8", "৯", "9")

// An amount taken at one time: a whole number up to 9, optionally with a half
// ("1", "½", "1½").
var amountRE = regexp.MustCompile(`^([1-9]?½|[1-9])$`)

// NormalizeAmount writes an amount the way it is stored: "1/2" and "0.5" become
// "½", "1.5" becomes "1½", "0" becomes "" (none). ok is false for anything else.
func NormalizeAmount(s string) (string, bool) {
	s = strings.TrimSpace(bnDigits.Replace(s))
	s = strings.NewReplacer("1/2", "½", ".5", "½", " ", "").Replace(s)
	s = strings.TrimPrefix(s, "0")
	if s == "" {
		return "", true
	}
	return s, amountRE.MatchString(s)
}

// ParseDosage reads "1+0+1" (morning, noon, night) and its variants "1-0-1",
// "½+0+½" and "1+1" (morning and night). ok is false when the dosage is
// written some other way ("as needed", "2 tsp thrice daily") or takes nothing.
func ParseDosage(dosage string) (amounts [3]string, ok bool) {
	parts := strings.FieldsFunc(dosage, func(r rune) bool { return r == '+' || r == '-' })
	switch len(parts) {
	case 3:
	case 2:
		parts = []string{parts[0], "0", parts[1]}
	default:
		return amounts, false
	}
	some := false
	for i, p := range parts {
		a, valid := NormalizeAmount(p)
		if !valid {
			return [3]string{}, false
		}
		amounts[i] = a
		some = some || a != ""
	}
	return amounts, some
}

var durationRE = regexp.MustCompile(`(?i)(\d{1,3})\s*(days?|d|din|দিন|weeks?|wk|w|সপ্তাহ|months?|mo|m|mas|মাস)`)

// ParseDuration reads "5 days", "2 weeks", "1 month", "৭ দিন" as a number of
// days (a month counts as 30). It returns 0 when it can't tell ("continue").
func ParseDuration(duration string) int {
	m := durationRE.FindStringSubmatch(bnDigits.Replace(duration))
	if m == nil {
		return 0
	}
	n, _ := strconv.Atoi(m[1])
	unit := strings.ToLower(m[2])
	switch {
	case strings.HasPrefix(unit, "w") || unit == "সপ্তাহ":
		n *= 7
	case strings.HasPrefix(unit, "m") || unit == "মাস":
		n *= 30
	}
	if n < 1 || n > 365 {
		return 0
	}
	return n
}
