package gate

import (
	"context"
	"os"
	"os/exec"
	"testing"

	"github.com/tamnd/githome-bench/budget"
	"github.com/tamnd/githome-bench/setup"
	"github.com/tamnd/githome-bench/slo"
)

// TestNixpkgsSmokeGate proves the write-path budget holds under the nixpkgs
// mix (35% W-meta, 20% R-meta, 15% X-cond, 15% R-git, 15% T-git). nixpkgs is
// the write-throughput stressor: the repo that loads the per-repo number
// allocator and the concurrent write path. This smoke gate seeds 200 issues
// and 200 PRs (to give the allocator depth) and fires a write-heavy workload.
// Because W-meta is not a budget-gated class (write latency is a separate gate
// from the interactive read budget), this test asserts the interactive read
// classes hold under write load, not a direct write SLO.
//
// GITHOME_BENCH_NIXPKGS_SCALE=1 also runs the scale gate with a larger corpus
// and the git tree-browse flatness assertion. Nightly CI sets it.
func TestNixpkgsSmokeGate(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skipf("git binary not on PATH: %v", err)
	}
	ctx := context.Background()

	// 200 issues + 200 PRs gives the allocator the depth pattern that nixpkgs
	// stresses: a deep number space where concurrent creates must still produce
	// unique, contiguous numbers.
	corpus := setup.CorpusWithPRs("NixOS", "nixpkgs", "master", 200, 200)
	env, err := setup.New(ctx, corpus, setup.BuildSmokeGit())
	if err != nil {
		t.Fatalf("build nixpkgs smoke env: %v", err)
	}
	defer env.Close()

	out := Run(ctx, env, Spec{Count: 1200, RPS: 200})
	for class, stat := range out.Result.Stats {
		t.Logf("%-15s count=%-5d errors=%-3d p50=%-10v p95=%-10v p99=%-10v max=%v",
			class, stat.Count, stat.Errors, stat.P50, stat.P95, stat.P99, stat.Max)
	}

	// The nixpkgs mix carries R-meta (20%) and X-cond (15%), so both classes
	// must appear in the measured result or the gate is vacuous.
	for _, class := range []budget.Class{budget.PointRead, budget.PaginatedRead} {
		if out.Result.Stats[class].Count == 0 {
			t.Fatalf("nixpkgs smoke: no %s requests measured; the workload did not cover the class", class)
		}
	}
	if !out.Report.Pass() {
		for _, v := range out.Report.Failures() {
			t.Errorf("nixpkgs smoke: %s", v.Reason)
		}
		t.Fatal("nixpkgs smoke gate did not hold the doc 10 budget")
	}
}

// TestNixpkgsScaleGate seeds a larger nixpkgs corpus and runs the scale gate
// with the nixpkgs-specific git repository (the 3 GiB monorepo). The flatness
// assertion for nixpkgs is path-scoped listing: the root tree browse and a
// deep-path listing must hold the R-git SLO even though the tree is hundreds
// of thousands of files wide. Set GITHOME_BENCH_NIXPKGS_GITREPO to a bare
// clone of NixOS/nixpkgs and GITHOME_BENCH_NIXPKGS_SCALE=1 to run.
func TestNixpkgsScaleGate(t *testing.T) {
	if os.Getenv("GITHOME_BENCH_NIXPKGS_SCALE") == "" {
		t.Skip("set GITHOME_BENCH_NIXPKGS_SCALE=1 to run the nixpkgs scale gate")
	}
	src := os.Getenv("GITHOME_BENCH_NIXPKGS_GITREPO")
	if src == "" {
		t.Skip("set GITHOME_BENCH_NIXPKGS_GITREPO=<path> to run the nixpkgs git scale gate")
	}
	if _, err := exec.LookPath("git"); err != nil {
		t.Skipf("git binary not on PATH: %v", err)
	}
	ctx := context.Background()

	small, err := setup.New(ctx, setup.CorpusWithPRs("NixOS", "nixpkgs", "master", 200, 200), setup.BuildSmokeGit())
	if err != nil {
		t.Fatalf("build small env: %v", err)
	}
	defer small.Close()

	// 5000 issues + 5000 PRs mirrors nixpkgs's half-million-deep number space at
	// a tractable scale, so the allocator and the R-meta paths are both stressed.
	giant, err := setup.New(ctx, setup.CorpusWithPRs("NixOS", "nixpkgs", "master", 5000, 5000), setup.CloneBare(src))
	if err != nil {
		t.Fatalf("build giant nixpkgs env from %s: %v", src, err)
	}
	defer giant.Close()

	smallOut := Run(ctx, small, Spec{Count: 1200, RPS: 200})
	giantOut := Run(ctx, giant, Spec{Count: 2400, RPS: 200})

	t.Log("nixpkgs small:")
	for class, stat := range smallOut.Result.Stats {
		t.Logf("  %-15s p99=%v", class, stat.P99)
	}
	t.Log("nixpkgs giant (5000 issues + 5000 PRs, real tree):")
	for class, stat := range giantOut.Result.Stats {
		t.Logf("  %-15s count=%-5d errors=%-3d p50=%-10v p95=%-10v p99=%-10v max=%v",
			class, stat.Count, stat.Errors, stat.P50, stat.P95, stat.P99, stat.Max)
	}

	if !giantOut.Report.Pass() {
		for _, v := range giantOut.Report.Failures() {
			t.Errorf("nixpkgs giant budget failure: %s", v.Reason)
		}
		t.Fatal("nixpkgs giant gate did not hold the doc 10 budget")
	}

	flat := slo.Flatness(smallOut.Result, giantOut.Result, flatnessTolerance)
	for _, v := range flat.Verdicts {
		t.Logf("flatness %-15s small_p99=%-10v giant_p99=%-10v ratio=%.2fx", v.Class, v.SmallP99, v.GiantP99, v.Ratio)
	}
	if !flat.Pass() {
		for _, v := range flat.Failures() {
			t.Errorf("nixpkgs flatness failure: %s", v.Reason)
		}
		t.Fatal("nixpkgs read SLO degraded from small to giant; monorepo tree browse is O(tree-size)")
	}
}
