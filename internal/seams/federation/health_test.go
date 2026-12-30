package federation

import (
	"testing"
	"time"
)

func TestClassifyHealthBoundaries(t *testing.T) {
	cases := []struct {
		age  int
		dead int
		want string
	}{
		{44, 0, "online"}, {45, 0, "degraded"}, {120, 0, "degraded"}, {121, 0, "offline"},
		{10, 1, "degraded"}, {121, 3, "offline"},
	}
	for _, c := range cases {
		if got := ClassifyHealth(time.Duration(c.age)*time.Second, c.dead); got != c.want {
			t.Errorf("age=%d dead=%d got %s want %s", c.age, c.dead, got, c.want)
		}
	}
}
