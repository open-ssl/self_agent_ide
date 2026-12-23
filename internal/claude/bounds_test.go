package claude

import "testing"

func TestTierBounds(t *testing.T) {
	cases := []struct {
		m      Mode
		lo, hi string
	}{
		{Mode{Primary: "light"}, "light", "mid"}, // Q&A, Safe, Auto
		{Mode{Primary: "mid"}, "light", "mid"},
		{Mode{Primary: "heavy"}, "light", "heavy"},                   // analysis
		{Mode{Primary: "light", Supervisor: true}, "light", "heavy"}, // code
		{Mode{Primary: "heavy", PermissionMode: "plan"}, "mid", "heavy"},
		{Mode{Primary: "light", MaxTier: "heavy"}, "light", "heavy"}, // explicit wins
		{Mode{Primary: "heavy", MaxTier: "mid", MinTier: "heavy"}, "mid", "mid"},
	}
	for _, c := range cases {
		if lo, hi := TierBounds(c.m); lo != c.lo || hi != c.hi {
			t.Errorf("%+v: got %s..%s want %s..%s", c.m, lo, hi, c.lo, c.hi)
		}
	}
}
