package gate

import (
	"context"
	"os"
	"os/exec"
	"testing"

	"github.com/tamnd/githome-bench/setup"
	"github.com/tamnd/githome-bench/slo"
)

// TestVscodeSmokeGate proves the R-meta and X-cond SLOs hold at a moderate
// issue count with the vscode request mix (45% X-cond, 50% R-meta, 0% R-git,
// 0% T-git). vscode is the metadata-at-scale stressor: the repo that breaks
// the R-meta SLO if the issue-list uses an offset scan or the 304 path pays
// the full marshal cost. No git repository is needed because vscode's mix is
// 0% R-git and 0% T-git. This gate runs on every PR.
func TestVscodeSmokeGate(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skipf("git binary not on PATH: %v", err)
	}
	ctx := context.Background()
	corpus := setup.SyntheticCorpus("microsoft", "vscode", "main", 200)
	env, err := setup.New(ctx, corpus, setup.BuildSmokeGit())
	if err != nil {
		t.Fatalf("build vscode smoke env: %v", err)
	}
	defer env.Close()

	out := Run(ctx, env, Spec{Count: 1200, RPS: 200})
	for class, stat := range out.Result.Stats {
		t.Logf("%-15s count=%-5d errors=%-3d p50=%-10v p95=%-10v p99=%-10v max=%v",
			class, stat.Count, stat.Errors, stat.P50, stat.P95, stat.P99, stat.Max)
	}
	if !out.Report.Pass() {
		for _, v := range out.Report.Failures() {
			t.Errorf("vscode smoke: %s", v.Reason)
		}
		t.Fatal("vscode smoke gate did not hold the doc 10 budget")
	}
}

// TestVscodeScaleGate runs the vscode gate at a larger corpus and asserts the
// R-meta p99 stays flat relative to the smoke corpus. The flatness assertion is
// the key real-world claim for vscode: the SLO proven at 200 issues must hold
// at 5,000 issues (25x), because any O(N) coupling in the issue list, search,
// or pagination would violate it. This is the per-box version of the flatness
// test that doc 09 section 3 requires for the real 303K-issue corpus.
//
// Set GITHOME_BENCH_VSCODE_SCALE=1 to run. Nightly CI sets it.
func TestVscodeScaleGate(t *testing.T) {
	if os.Getenv("GITHOME_BENCH_VSCODE_SCALE") == "" {
		t.Skip("set GITHOME_BENCH_VSCODE_SCALE=1 to run the vscode flatness gate")
	}
	if _, err := exec.LookPath("git"); err != nil {
		t.Skipf("git binary not on PATH: %v", err)
	}
	ctx := context.Background()

	small, err := setup.New(ctx, setup.SyntheticCorpus("microsoft", "vscode", "main", 200), setup.BuildSmokeGit())
	if err != nil {
		t.Fatalf("build small env: %v", err)
	}
	defer small.Close()

	giant, err := setup.New(ctx, setup.SyntheticCorpus("microsoft", "vscode", "main", 5000), setup.BuildSmokeGit())
	if err != nil {
		t.Fatalf("build giant env: %v", err)
	}
	defer giant.Close()

	smallOut := Run(ctx, small, Spec{Count: 1200, RPS: 200})
	giantOut := Run(ctx, giant, Spec{Count: 2400, RPS: 200})

	t.Log("vscode small (200 issues):")
	for class, stat := range smallOut.Result.Stats {
		t.Logf("  %-15s p99=%v", class, stat.P99)
	}
	t.Log("vscode giant (5000 issues):")
	for class, stat := range giantOut.Result.Stats {
		t.Logf("  %-15s count=%-5d errors=%-3d p50=%-10v p95=%-10v p99=%-10v max=%v",
			class, stat.Count, stat.Errors, stat.P50, stat.P95, stat.P99, stat.Max)
	}

	if !giantOut.Report.Pass() {
		for _, v := range giantOut.Report.Failures() {
			t.Errorf("vscode giant budget failure: %s", v.Reason)
		}
		t.Fatal("vscode giant gate did not hold the doc 10 budget")
	}

	flat := slo.Flatness(smallOut.Result, giantOut.Result, flatnessTolerance)
	for _, v := range flat.Verdicts {
		t.Logf("flatness %-15s small_p99=%-10v giant_p99=%-10v ratio=%.2fx", v.Class, v.SmallP99, v.GiantP99, v.Ratio)
	}
	if !flat.Pass() {
		for _, v := range flat.Failures() {
			t.Errorf("vscode flatness failure: %s", v.Reason)
		}
		t.Fatal("vscode read SLO degraded from small to giant; issue-list is growing with the corpus")
	}
}
