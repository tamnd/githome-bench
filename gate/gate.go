// Package gate runs a workload against a seeded environment and checks the
// result against the budget. It is the layer that ties the others together: it
// asks the realworld package for a synthetic-mix schedule shaped like the repo,
// binds that schedule to the environment's real ids through the workload package,
// fires it through the benchload open-model harness, and hands the result to the
// slo package for a verdict. The gates' tests and the command both drive a run
// through here, so a manual run and a CI run exercise the identical path.
package gate

import (
	"context"
	"time"

	"github.com/tamnd/githome-bench/benchload"
	"github.com/tamnd/githome-bench/budget"
	"github.com/tamnd/githome-bench/setup"
	"github.com/tamnd/githome-bench/slo"
	"github.com/tamnd/githome-bench/workload"
	"github.com/tamnd/githome/realworld"
)

// Spec parameterizes a run: how many requests to fire, at what rate, and what
// fraction of the schedule to treat as warmup before the steady-state window the
// gate is computed over. The defaults are filled in by Run when a field is zero.
type Spec struct {
	Count      int
	RPS        int
	WarmupFrac float64
}

func (s Spec) withDefaults() Spec {
	if s.Count <= 0 {
		s.Count = 2000
	}
	if s.RPS <= 0 {
		// An interactive offered rate, deliberately below the single-box
		// throughput cliff: the doc 10 budget is the per-request latency at
		// interactive load, not the saturation throughput, and a rate that
		// queues the server would measure the queue, not the read. The
		// saturation point is its own measurement (doc 08, the SQLite ceiling),
		// surfaced by the command rather than gated here.
		s.RPS = 200
	}
	if s.WarmupFrac <= 0 {
		s.WarmupFrac = 0.1
	}
	return s
}

// Outcome is everything a run produced: the schedule it fired, the measured
// per-class result, and the budget verdict. Keeping the plan lets a report show
// the mix the load was shaped by, per the no-silent-caps rule.
type Outcome struct {
	Plan   realworld.ReplayPlan
	Result benchload.Result
	Report slo.Report
}

// Run fires a synthetic-mix workload shaped like the environment's repo against
// its server and checks the steady-state result against the budget. The mix
// comes from the githome realworld package keyed on the repo's owner/name, so a
// known repo is loaded at its real shape and an unknown one at the aggregate
// platform mix. The warmup window is dropped from the measured result so the
// gate reflects steady state, not the cold first connections.
//
// Only the interactive classes (PointRead and PaginatedRead) are fired. Transport
// is excluded because it is out of the interactive budget by design: doc 10 says
// transport is "governed by pack streaming and the bytes on the wire" and has no
// latency ceiling. Firing upload-pack at rate for a transport-heavy repo like
// linux would saturate the server with git processes and distort the read
// measurements the gate exists to protect. The transport gate runs separately, at
// the nightly and weekly tiers, as a throughput measurement rather than a latency
// gate.
func Run(ctx context.Context, env *setup.Env, spec Spec) Outcome {
	spec = spec.withDefaults()
	nwo := env.Targets.Owner + "/" + env.Targets.Name
	plan := realworld.PlanSyntheticMix(nwo, realworld.MixFor(nwo), spec.Count, spec.RPS)
	ops := workload.Build(plan, env.Targets)

	// Keep only the interactive-class ops. The transport and write classes are
	// not part of the latency budget and must not load the server during the
	// gate run.
	interactive := ops[:0]
	for _, op := range ops {
		if budget.For(op.Class).Bounded() {
			interactive = append(interactive, op)
		}
	}
	ops = interactive

	total := time.Duration(spec.Count) * time.Second / time.Duration(spec.RPS)
	warmup := time.Duration(float64(total) * spec.WarmupFrac)

	res := benchload.Run(ctx, env.Server.URL, ops, benchload.Options{Warmup: warmup})
	return Outcome{Plan: plan, Result: res, Report: slo.Check(res)}
}
