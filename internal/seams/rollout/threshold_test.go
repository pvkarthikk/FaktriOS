package rollout

import "testing"

func TestThresholdExceeded(t *testing.T) {
	f := func(v float64) *float64 { return &v }
	cases := []struct {
		name                string
		failed, size, maxF  int
		pct                 *float64
		want                bool
	}{
		{"none failed", 0, 4, 1, nil, false},
		{"max_failed=1 equality", 1, 4, 1, nil, true},
		{"below count", 1, 4, 2, nil, false},
		{"count equality", 2, 4, 2, nil, true},
		{"pct equality", 1, 4, 5, f(25), true},
		{"pct below", 1, 4, 5, f(26), false},
		{"zero pct no failures", 0, 4, 5, f(0), false},
		{"zero pct zero tolerance", 1, 10, 5, f(0), true},
	}
	for _, c := range cases {
		if got := ThresholdExceeded(c.failed, c.size, c.maxF, c.pct); got != c.want {
			t.Errorf("%s: got %v want %v", c.name, got, c.want)
		}
	}
}
