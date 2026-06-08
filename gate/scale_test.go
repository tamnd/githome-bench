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

// flatnessTolerance is how much the giant-corpus p99 may exceed the small-corpus
// p99 before the read is judged to grow with the repository. It is generous: the
// point of the budget is that an interactive read is an index seek whose cost
// does not scale with the corpus, so even a 3x drift between a five-file repo and
// a 1.45M-commit kernel is a wide margin that still catches a read that has gone
// linear in the repo size.
const flatnessTolerance = 3.0

// giantIssues is how many synthetic issues the giant corpus seeds, so the
// metadata point and paginated reads are exercised against a non-trivial table
// while the git reads run against the real giant. It is small next to the kernel
// git history because the metadata-at-scale stress has its own gate in the
// githome suite; here it only needs enough rows to page.
const giantIssues = 5000

// TestScaleGate is the giant-corpus performance gate and the flatness assertion
// the whole real-world series exists to make. It seeds a real repository's git
// history (point GITHOME_BENCH_GITREPO at a bare or working clone, a full
// torvalds/linux is what it is meant for) behind the same server the smoke gate
// uses, fires the same shape of workload, and requires two things: the giant run
// holds the doc 10 budget on its own, and its interactive read p99 has not
// degraded past the flatness tolerance relative to the smoke corpus. The second
// is the real test: a read whose cost grows with the repository would pass the
// smoke gate and fail here, which is exactly the regression the budget is written
// to catch.
//
//	GITHOME_BENCH_GITREPO=/path/to/linux.git \
//	  go test ./gate -run TestScaleGate -v -timeout 30m
//
// It is skipped when the variable is unset, so the ordinary suite never pays the
// clone.
func TestScaleGate(t *testing.T) {
	src := os.Getenv("GITHOME_BENCH_GITREPO")
	if src == "" {
		t.Skip("set GITHOME_BENCH_GITREPO=<path to a real repo> to run the giant-corpus and flatness gate")
	}
	if _, err := exec.LookPath("git"); err != nil {
		t.Skipf("git binary not on PATH: %v", err)
	}
	ctx := context.Background()

	small, err := setup.New(ctx, setup.SmokeCorpus(), setup.BuildSmokeGit())
	if err != nil {
		t.Fatalf("build smoke environment: %v", err)
	}
	defer small.Close()

	giant, err := setup.New(ctx, setup.SyntheticCorpus("torvalds", "linux", "master", giantIssues), setup.CloneBare(src))
	if err != nil {
		t.Fatalf("build giant environment from %s: %v", src, err)
	}
	defer giant.Close()

	smallOut := Run(ctx, small, Spec{Count: 1200, RPS: 200})
	giantOut := Run(ctx, giant, Spec{Count: 2400, RPS: 200})

	// PointRead must always be measured: R-git is the dominant linux class
	// and 5.5 routes its point reads through the pooled cat-file.
	// PaginatedRead coverage depends on the repo mix; linux is 0% R-meta so the
	// only paginated path (commit-list log) is still slow and excluded from the
	// workload until the log iterator is pooled. A future gate asserts it.
	if giantOut.Result.Stats[budget.PointRead].Count == 0 {
		t.Fatalf("no point-read requests were measured on the giant; the workload did not exercise the class")
	}
	t.Log("giant per-class result:")
	for class, stat := range giantOut.Result.Stats {
		t.Logf("  %-15s count=%-5d errors=%-3d p50=%-10v p95=%-10v p99=%-10v max=%v",
			class, stat.Count, stat.Errors, stat.P50, stat.P95, stat.P99, stat.Max)
	}

	if !giantOut.Report.Pass() {
		for _, v := range giantOut.Report.Failures() {
			t.Errorf("giant budget failure: %s", v.Reason)
		}
		t.Fatal("giant gate did not hold the doc 10 budget")
	}

	flat := slo.Flatness(smallOut.Result, giantOut.Result, flatnessTolerance)
	for _, v := range flat.Verdicts {
		t.Logf("flatness %-15s small_p99=%-10v giant_p99=%-10v ratio=%.2fx", v.Class, v.SmallP99, v.GiantP99, v.Ratio)
	}
	if !flat.Pass() {
		for _, v := range flat.Failures() {
			t.Errorf("flatness failure: %s", v.Reason)
		}
		t.Fatal("read SLO degraded from the small corpus to the giant; an interactive read is growing with the repository")
	}
}
