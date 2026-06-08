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

// TestKubernetesSmokeGate proves the interactive read SLOs hold under the
// kubernetes mix (55% W-meta event-amplified, 20% R-meta, 20% X-cond, 5% T-git,
// 0% R-git). kubernetes is the automation-events stressor: a repo with high
// event amplification per issue (Prow bot fleet), dense commit statuses, and
// the highest event+job write rate of the five. This gate seeds a corpus with
// timeline events (the kubernetes-style amplification pattern) and asserts the
// read classes remain fast while the write path is exercised concurrently.
//
// The W-meta class is excluded from the interactive read gate because writes
// have their own SLO gate (write latency, doc 01 W-meta, not doc 10 budget).
// The check here is that event amplification on the write side does not
// contaminate the read-side latency — the shared-server isolation proof.
func TestKubernetesSmokeGate(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skipf("git binary not on PATH: %v", err)
	}
	ctx := context.Background()

	// kubernetes-style corpus: 10 events per issue (near the ~14 event/issue
	// rate the Active cohort model specifies) across 100 issues, seeded to make
	// the events table non-trivial without the full kubernetes history.
	corpus := setup.CorpusWithTimeline("kubernetes", "kubernetes", "master", 100, 10)
	env, err := setup.New(ctx, corpus, setup.BuildSmokeGit())
	if err != nil {
		t.Fatalf("build kubernetes smoke env: %v", err)
	}
	defer env.Close()

	out := Run(ctx, env, Spec{Count: 1200, RPS: 200})
	for class, stat := range out.Result.Stats {
		t.Logf("%-15s count=%-5d errors=%-3d p50=%-10v p95=%-10v p99=%-10v max=%v",
			class, stat.Count, stat.Errors, stat.P50, stat.P95, stat.P99, stat.Max)
	}

	// kubernetes mix carries R-meta (20%) and X-cond (20%), both must appear.
	for _, class := range []budget.Class{budget.PointRead, budget.PaginatedRead} {
		if out.Result.Stats[class].Count == 0 {
			t.Fatalf("kubernetes smoke: no %s requests measured", class)
		}
	}
	if !out.Report.Pass() {
		for _, v := range out.Report.Failures() {
			t.Errorf("kubernetes smoke: %s", v.Reason)
		}
		t.Fatal("kubernetes smoke gate did not hold the doc 10 budget")
	}
}

// TestKubernetesScaleGate seeds a larger kubernetes corpus and asserts the read
// SLOs stay flat relative to the smoke corpus. kubernetes is the event-amplified
// giant: its ~14 events/issue ratio means the events table grows much faster than
// the issue count, which is the hidden O(N) coupling the flatness test catches.
// Set GITHOME_BENCH_K8S_SCALE=1 and optionally GITHOME_BENCH_K8S_GITREPO to run.
func TestKubernetesScaleGate(t *testing.T) {
	if os.Getenv("GITHOME_BENCH_K8S_SCALE") == "" {
		t.Skip("set GITHOME_BENCH_K8S_SCALE=1 to run the kubernetes scale gate")
	}
	if _, err := exec.LookPath("git"); err != nil {
		t.Skipf("git binary not on PATH: %v", err)
	}
	ctx := context.Background()

	var smallFill, giantFill setup.GitFiller
	smallFill = setup.BuildSmokeGit()
	if src := os.Getenv("GITHOME_BENCH_K8S_GITREPO"); src != "" {
		giantFill = setup.CloneBare(src)
	} else {
		giantFill = setup.BuildSmokeGit()
		t.Log("GITHOME_BENCH_K8S_GITREPO not set; using smoke git for git reads")
	}

	small, err := setup.New(ctx, setup.CorpusWithTimeline("kubernetes", "kubernetes", "master", 100, 10), smallFill)
	if err != nil {
		t.Fatalf("build small env: %v", err)
	}
	defer small.Close()

	// 2000 issues, 14 events each: 28,000 event rows. This exercises the events
	// table join path that a naively indexed query would pay O(events) on, while
	// keeping the seed tractable for nightly CI.
	giant, err := setup.New(ctx, setup.CorpusWithTimeline("kubernetes", "kubernetes", "master", 2000, 14), giantFill)
	if err != nil {
		t.Fatalf("build kubernetes giant env: %v", err)
	}
	defer giant.Close()

	smallOut := Run(ctx, small, Spec{Count: 1200, RPS: 200})
	giantOut := Run(ctx, giant, Spec{Count: 2400, RPS: 200})

	t.Log("kubernetes small (100 issues, 10 events each):")
	for class, stat := range smallOut.Result.Stats {
		t.Logf("  %-15s p99=%v", class, stat.P99)
	}
	t.Log("kubernetes giant (2000 issues, 14 events each):")
	for class, stat := range giantOut.Result.Stats {
		t.Logf("  %-15s count=%-5d errors=%-3d p50=%-10v p95=%-10v p99=%-10v max=%v",
			class, stat.Count, stat.Errors, stat.P50, stat.P95, stat.P99, stat.Max)
	}

	if !giantOut.Report.Pass() {
		for _, v := range giantOut.Report.Failures() {
			t.Errorf("kubernetes giant budget failure: %s", v.Reason)
		}
		t.Fatal("kubernetes giant gate did not hold the doc 10 budget")
	}

	flat := slo.Flatness(smallOut.Result, giantOut.Result, flatnessTolerance)
	for _, v := range flat.Verdicts {
		t.Logf("flatness %-15s small_p99=%-10v giant_p99=%-10v ratio=%.2fx", v.Class, v.SmallP99, v.GiantP99, v.Ratio)
	}
	if !flat.Pass() {
		for _, v := range flat.Failures() {
			t.Errorf("kubernetes flatness failure: %s", v.Reason)
		}
		t.Fatal("kubernetes read SLO degraded; event-amplified corpus is growing with the events table")
	}
}
