package launcher

import "testing"

func TestParsePlayerXP(t *testing.T) {
	if p := ParsePlayerXP([]byte(`{"xp": 450, "level": 4, "tutorial_xp": 30}`)); p.Level != 4 || p.XP != 450 {
		t.Fatalf("got %+v", p)
	}
	for _, bad := range []string{``, `{`, `{"level":0,"xp":5}`, `{"level":100,"xp":5}`, `{"level":3,"xp":-1}`} {
		if p := ParsePlayerXP([]byte(bad)); p.Level != 0 {
			t.Fatalf("%q should be the zero value, got %+v", bad, p)
		}
	}
}

func TestPlayerXPMaxNeverLowers(t *testing.T) {
	a, b := PlayerXP{Level: 5, XP: 900}, PlayerXP{Level: 3, XP: 300}
	if a.Max(b) != a || b.Max(a) != a {
		t.Fatal("the higher XP must win")
	}
}
