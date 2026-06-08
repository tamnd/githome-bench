package budget

import (
	"testing"
	"time"
)

func TestInteractiveClassesAreBoundedAt25ms(t *testing.T) {
	for _, c := range []Class{PointRead, PaginatedRead} {
		ceil := For(c)
		if !ceil.Bounded() {
			t.Errorf("%s should be bounded by a latency ceiling", c)
		}
		if ceil.P99 != 25*time.Millisecond {
			t.Errorf("%s ceiling = %s, want 25ms", c, ceil.P99)
		}
	}
}

func TestBulkAndTransportAreUnbounded(t *testing.T) {
	for _, c := range []Class{BulkRead, Transport} {
		if For(c).Bounded() {
			t.Errorf("%s should carry no latency ceiling", c)
		}
	}
}

func TestUnknownClassIsUnbounded(t *testing.T) {
	if For(Class("nonsense")).Bounded() {
		t.Error("an unknown class must not be held to a latency it was never given")
	}
}

func TestInteractiveP99MatchesTable(t *testing.T) {
	if InteractiveP99() != For(PointRead).P99 {
		t.Error("InteractiveP99 must match the point-read ceiling in the table")
	}
}
