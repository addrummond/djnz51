package bench

import "testing"

func TestGate(t *testing.T) {
	if score(105, 100) != "passing" || score(106, 100) != "over-budget" || score(0, 0) != "unscored" || score(77, 73) != "over-budget" {
		t.Fatal("incorrect size threshold")
	}
}
