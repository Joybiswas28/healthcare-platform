package medplan

import "testing"

func TestParseDosage(t *testing.T) {
	cases := []struct {
		in   string
		want [3]string
		ok   bool
	}{
		{"1+0+1", [3]string{"1", "", "1"}, true},
		{"1 + 1 + 1", [3]string{"1", "1", "1"}, true},
		{"0-0-1", [3]string{"", "", "1"}, true},
		{"½+0+½", [3]string{"½", "", "½"}, true},
		{"1/2+0+1/2", [3]string{"½", "", "½"}, true},
		{"1.5+0+0", [3]string{"1½", "", ""}, true},
		{"১+০+১", [3]string{"1", "", "1"}, true},
		{"1+1", [3]string{"1", "", "1"}, true},
		{"2+2+2", [3]string{"2", "2", "2"}, true},
		{"0+0+0", [3]string{}, false},
		{"as needed", [3]string{}, false},
		{"2 tsp thrice daily", [3]string{}, false},
		{"1+0+1+1", [3]string{}, false},
		{"10+0+0", [3]string{}, false},
		{"", [3]string{}, false},
	}
	for _, c := range cases {
		got, ok := ParseDosage(c.in)
		if got != c.want || ok != c.ok {
			t.Errorf("ParseDosage(%q) = %q, %v; want %q, %v", c.in, got, ok, c.want, c.ok)
		}
	}
}

func TestParseDuration(t *testing.T) {
	cases := map[string]int{
		"5 days": 5, "7 Days": 7, "1 day": 1, "10d": 10,
		"2 weeks": 14, "1 week": 7, "1 month": 30, "3 months": 90,
		"৭ দিন": 7, "২ সপ্তাহ": 14, "১ মাস": 30, "14 din": 14,
		"continue": 0, "চলবে": 0, "": 0, "0 days": 0, "2 years": 0,
	}
	for in, want := range cases {
		if got := ParseDuration(in); got != want {
			t.Errorf("ParseDuration(%q) = %d, want %d", in, got, want)
		}
	}
}
