package slo

import (
	"testing"
	"time"

	"github.com/tamnd/githome-bench/benchload"
	"github.com/tamnd/githome-bench/budget"
)

func result(stats ...benchload.ClassStat) benchload.Result {
	m := make(map[budget.Class]benchload.ClassStat, len(stats))
	for _, s := range stats {
		m[s.Class] = s
	}
	return benchload.Result{Stats: m}
}

func TestCheckPassesUnderCeiling(t *testing.T) {
	res := result(
		benchload.ClassStat{Class: budget.PointRead, Count: 100, P99: 12 * time.Millisecond},
		benchload.ClassStat{Class: budget.PaginatedRead, Count: 100, P99: 18 * time.Millisecond},
	)
	rep := Check(res)
	if !rep.Pass() {
		t.Fatalf("expected pass, failures: %v", rep.Failures())
	}
	if len(rep.Verdicts) != 2 {
		t.Errorf("expected 2 verdicts, got %d", len(rep.Verdicts))
	}
}

func TestCheckFailsOverCeiling(t *testing.T) {
	res := result(benchload.ClassStat{Class: budget.PointRead, Count: 100, P99: 40 * time.Millisecond})
	rep := Check(res)
	if rep.Pass() {
		t.Fatal("expected fail: 40ms p99 is over the 25ms ceiling")
	}
	if len(rep.Failures()) != 1 {
		t.Errorf("expected 1 failure, got %d", len(rep.Failures()))
	}
}

func TestCheckFailsOnTransportErrors(t *testing.T) {
	res := result(benchload.ClassStat{Class: budget.PointRead, Count: 100, Errors: 3, P99: 5 * time.Millisecond})
	if Check(res).Pass() {
		t.Fatal("a class with transport errors must fail even when its latency is under the ceiling")
	}
}

func TestCheckSkipsUnboundedAndEmptyClasses(t *testing.T) {
	res := result(
		benchload.ClassStat{Class: budget.Transport, Count: 100, P99: time.Second},
		benchload.ClassStat{Class: budget.BulkRead, Count: 100, P99: time.Second},
		benchload.ClassStat{Class: budget.PointRead, Count: 0},
	)
	rep := Check(res)
	if len(rep.Verdicts) != 0 {
		t.Errorf("unbounded and empty classes should produce no verdicts, got %d", len(rep.Verdicts))
	}
	if !rep.Pass() {
		t.Error("an empty report passes vacuously")
	}
}

func TestFlatnessPassesWhenReadStaysFlat(t *testing.T) {
	small := result(benchload.ClassStat{Class: budget.PointRead, Count: 100, P99: 10 * time.Millisecond})
	giant := result(benchload.ClassStat{Class: budget.PointRead, Count: 100, P99: 14 * time.Millisecond})
	rep := Flatness(small, giant, 3.0)
	if !rep.Pass() {
		t.Fatalf("1.4x growth under 3x tolerance and under the ceiling should pass: %v", rep.Failures())
	}
}

func TestFlatnessFailsWhenGiantBreaksCeiling(t *testing.T) {
	small := result(benchload.ClassStat{Class: budget.PointRead, Count: 100, P99: 10 * time.Millisecond})
	giant := result(benchload.ClassStat{Class: budget.PointRead, Count: 100, P99: 30 * time.Millisecond})
	if Flatness(small, giant, 100.0).Pass() {
		t.Fatal("a giant p99 over the 25ms ceiling must fail flatness even within the ratio tolerance")
	}
}

func TestFlatnessFailsWhenRatioExceedsTolerance(t *testing.T) {
	small := result(benchload.ClassStat{Class: budget.PointRead, Count: 100, P99: 2 * time.Millisecond})
	giant := result(benchload.ClassStat{Class: budget.PointRead, Count: 100, P99: 20 * time.Millisecond})
	rep := Flatness(small, giant, 3.0)
	if rep.Pass() {
		t.Fatal("10x growth over a 3x tolerance must fail even though 20ms is under the ceiling")
	}
}
