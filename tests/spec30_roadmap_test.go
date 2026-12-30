package tests

import (
	"os"
	"regexp"
	"testing"
)

// SPEC-30: every S1–S21 id has exactly one roadmap tier-matrix entry.
func TestSPEC30_RoadmapListsEachSecurityControlOnce(t *testing.T) {
	b, err := os.ReadFile("../docs/spec/07-roadmap-and-tech-stack.md")
	if err != nil {
		t.Fatal(err)
	}
	re := regexp.MustCompile("(?m)^\\| `S(\\d+)` \\|")
	counts := map[string]int{}
	for _, m := range re.FindAllStringSubmatch(string(b), -1) {
		counts[m[1]]++
	}
	for i := 1; i <= 21; i++ {
		k := itoa(i)
		if counts[k] != 1 {
			t.Errorf("S%s has %d roadmap entries, want 1", k, counts[k])
		}
	}
	if len(counts) != 21 {
		t.Errorf("expected 21 distinct S ids, got %d", len(counts))
	}
}

func itoa(i int) string {
	if i < 10 {
		return string(rune('0' + i))
	}
	return string(rune('0'+i/10)) + string(rune('0'+i%10))
}
