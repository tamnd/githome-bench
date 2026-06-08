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

// TestRustSmokeGate proves the R-meta SLO holds under the rust request mix
// (35% R-meta, 20% R-git, 15% X-cond, 15% T-git, 15% W-meta). rust is the
// review-heavy stressor: it stresses the review-comment thread assembly
// and submodule tree rendering. This gate seeds a corpus with review comments
// anchored to PRs and asserts the read paths hold while review assembly runs.
//
// The test also covers the submodule tree path through the R-git class: the
// smoke git repository does not contain submodule entries (mode 160000), but
// the operator test in githome/api/rest/rust_operators_test.go checks
// submodule rendering directly. This gate focuses on the latency assertion.
func TestRustSmokeGate(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skipf("git binary not on PATH: %v", err)
	}
	ctx := context.Background()

	// rust-style corpus: 50 issues + 50 PRs, each PR with 5 inline review
	// comments, matching the review-dense pattern the rust-lang/rust corpus
	// shows in its real PR history.
	corpus := setup.CorpusWithReviews("rust-lang", "rust", "master", 50, 50, 5)
	env, err := setup.New(ctx, corpus, setup.BuildSmokeGit())
	if err != nil {
		t.Fatalf("build rust smoke env: %v", err)
	}
	defer env.Close()

	out := Run(ctx, env, Spec{Count: 1200, RPS: 200})
	for class, stat := range out.Result.Stats {
		t.Logf("%-15s count=%-5d errors=%-3d p50=%-10v p95=%-10v p99=%-10v max=%v",
			class, stat.Count, stat.Errors, stat.P50, stat.P95, stat.P99, stat.Max)
	}

	// rust mix carries R-meta (35%) and X-cond (15%), so both must appear.
	if out.Result.Stats[budget.PointRead].Count == 0 {
		t.Fatalf("rust smoke: no PointRead requests measured; workload did not cover R-meta")
	}
	if !out.Report.Pass() {
		for _, v := range out.Report.Failures() {
			t.Errorf("rust smoke: %s", v.Reason)
		}
		t.Fatal("rust smoke gate did not hold the doc 10 budget")
	}
}

// TestRustScaleGate seeds a larger review-heavy corpus and asserts the R-meta
// SLO stays flat. rust's review threads are the primary stressor: deep inline
// threads where N+1 queries on thread reassembly would show up as the corpus
// grows. Set GITHOME_BENCH_RUST_SCALE=1 and optionally GITHOME_BENCH_RUST_GITREPO
// to a bare clone of rust-lang/rust to run.
func TestRustScaleGate(t *testing.T) {
	if os.Getenv("GITHOME_BENCH_RUST_SCALE") == "" {
		t.Skip("set GITHOME_BENCH_RUST_SCALE=1 to run the rust scale gate")
	}
	if _, err := exec.LookPath("git"); err != nil {
		t.Skipf("git binary not on PATH: %v", err)
	}
	ctx := context.Background()

	var giantFill setup.GitFiller
	if src := os.Getenv("GITHOME_BENCH_RUST_GITREPO"); src != "" {
		giantFill = setup.CloneBare(src)
	} else {
		giantFill = setup.BuildSmokeGit()
		t.Log("GITHOME_BENCH_RUST_GITREPO not set; using smoke git (submodule tree reads will use fixture objects)")
	}

	small, err := setup.New(ctx, setup.CorpusWithReviews("rust-lang", "rust", "master", 50, 50, 5), setup.BuildSmokeGit())
	if err != nil {
		t.Fatalf("build small env: %v", err)
	}
	defer small.Close()

	// 500 PRs, 8 review comments each: 4,000 review_comments rows. This is the
	// scale that makes an N+1 across threads visible: the detail view for a PR
	// with 8 comments costs 1 query without batch loading and 8 with N+1.
	giant, err := setup.New(ctx, setup.CorpusWithReviews("rust-lang", "rust", "master", 500, 500, 8), giantFill)
	if err != nil {
		t.Fatalf("build rust giant env: %v", err)
	}
	defer giant.Close()

	smallOut := Run(ctx, small, Spec{Count: 1200, RPS: 200})
	giantOut := Run(ctx, giant, Spec{Count: 2400, RPS: 200})

	t.Log("rust small (50 PRs, 5 review comments each):")
	for class, stat := range smallOut.Result.Stats {
		t.Logf("  %-15s p99=%v", class, stat.P99)
	}
	t.Log("rust giant (500 PRs, 8 review comments each):")
	for class, stat := range giantOut.Result.Stats {
		t.Logf("  %-15s count=%-5d errors=%-3d p50=%-10v p95=%-10v p99=%-10v max=%v",
			class, stat.Count, stat.Errors, stat.P50, stat.P95, stat.P99, stat.Max)
	}

	if !giantOut.Report.Pass() {
		for _, v := range giantOut.Report.Failures() {
			t.Errorf("rust giant budget failure: %s", v.Reason)
		}
		t.Fatal("rust giant gate did not hold the doc 10 budget")
	}

	flat := slo.Flatness(smallOut.Result, giantOut.Result, flatnessTolerance)
	for _, v := range flat.Verdicts {
		t.Logf("flatness %-15s small_p99=%-10v giant_p99=%-10v ratio=%.2fx", v.Class, v.SmallP99, v.GiantP99, v.Ratio)
	}
	if !flat.Pass() {
		for _, v := range flat.Failures() {
			t.Errorf("rust flatness failure: %s", v.Reason)
		}
		t.Fatal("rust read SLO degraded; review-thread assembly is O(review-comment-count)")
	}
}
