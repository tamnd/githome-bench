package gate

import (
	"context"
	"os/exec"
	"testing"

	"github.com/tamnd/githome-bench/budget"
	"github.com/tamnd/githome-bench/setup"
)

// TestSmokeGate is the per-PR performance gate of the RW-smoke tier. It seeds the
// small synthetic corpus and a small built-from-scratch git repository, stands up
// the in-process server, fires a synthetic-mix workload through the open-model
// harness, and requires the steady-state result to hold the doc 10 budget for
// every interactive class. It proves the whole pipeline end to end (seed, serve,
// load, gate) without cloning any real repository, so it is cheap enough to run
// on every change, and it fails loudly if a read regresses past its ceiling even
// on a tiny corpus.
func TestSmokeGate(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skipf("git binary not on PATH: %v", err)
	}
	ctx := context.Background()

	env, err := setup.New(ctx, setup.SmokeCorpus(), setup.BuildSmokeGit())
	if err != nil {
		t.Fatalf("build smoke environment: %v", err)
	}
	defer env.Close()

	out := Run(ctx, env, Spec{Count: 1200, RPS: 200})

	// The mix must have exercised both interactive classes, or the gate would
	// pass vacuously by never measuring the budget it claims to enforce.
	for _, class := range []budget.Class{budget.PointRead, budget.PaginatedRead} {
		if out.Result.Stats[class].Count == 0 {
			t.Fatalf("no %s requests were measured; the workload did not exercise the class", class)
		}
	}
	for class, stat := range out.Result.Stats {
		t.Logf("%-15s count=%-5d errors=%-3d p50=%-10v p95=%-10v p99=%-10v max=%v",
			class, stat.Count, stat.Errors, stat.P50, stat.P95, stat.P99, stat.Max)
	}
	if !out.Report.Pass() {
		for _, v := range out.Report.Failures() {
			t.Errorf("budget failure: %s", v.Reason)
		}
		t.Fatal("smoke gate did not hold the doc 10 budget")
	}
}
