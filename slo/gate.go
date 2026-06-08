// Package slo turns a benchload result into a pass-or-fail verdict against the
// doc 10 budget. It is the arbiter the CI gates call: a run does not "look fast",
// it either holds the budget for every bounded class or it fails with the class,
// the ceiling, and the measured percentile named. It also holds the flatness
// gate, which is the assertion that the whole real-world series exists to make:
// the read SLO must not degrade as the corpus grows from a small fixture to a
// real giant, because an interactive read whose cost grows with the repository
// is the bug the budget is written to catch.
package slo

import (
	"fmt"
	"time"

	"github.com/tamnd/githome-bench/benchload"
	"github.com/tamnd/githome-bench/budget"
)

// Verdict is the result of checking one class against its ceiling: the class,
// the ceiling it was held to, the measured p99, and whether it passed. Reason
// carries a human-readable line for a failed verdict and is empty on a pass.
type Verdict struct {
	Class  budget.Class
	P99    time.Duration
	Budget time.Duration
	Pass   bool
	Reason string
}

// Report is the full verdict of a run: one entry per class that carries a
// latency ceiling and was actually measured. A class with no ceiling (bulk,
// transport) is not reported here because it is checked by other gates (cap,
// first page, streaming), not by latency.
type Report struct {
	Verdicts []Verdict
}

// Pass reports whether every verdict in the report passed. An empty report
// passes vacuously, so a caller that expects to have measured a class must check
// the verdict count itself rather than reading silence as success.
func (r Report) Pass() bool {
	for _, v := range r.Verdicts {
		if !v.Pass {
			return false
		}
	}
	return true
}

// Failures returns just the verdicts that did not pass, for an error message
// that names only what broke.
func (r Report) Failures() []Verdict {
	var out []Verdict
	for _, v := range r.Verdicts {
		if !v.Pass {
			out = append(out, v)
		}
	}
	return out
}

// Check evaluates a benchload result against the budget. For each class that
// carries a latency ceiling and has at least one measured sample, it compares
// the measured p99 to the ceiling and records a verdict. A bounded class that
// returned any transport errors fails regardless of its latency, because a run
// where requests did not complete has not demonstrated the budget holds.
func Check(res benchload.Result) Report {
	var rep Report
	for class, stat := range res.Stats {
		ceil := budget.For(class)
		if !ceil.Bounded() || stat.Count == 0 {
			continue
		}
		v := Verdict{Class: class, P99: stat.P99, Budget: ceil.P99, Pass: true}
		switch {
		case stat.Errors > 0:
			v.Pass = false
			v.Reason = fmt.Sprintf("%s: %d of %d requests failed at the transport level", class, stat.Errors, stat.Count)
		case stat.P99 > ceil.P99:
			v.Pass = false
			v.Reason = fmt.Sprintf("%s: p99 %s exceeds the %s ceiling", class, stat.P99.Round(time.Microsecond), ceil.P99)
		}
		rep.Verdicts = append(rep.Verdicts, v)
	}
	return rep
}

// FlatnessVerdict is the result of comparing one class between a small-corpus run
// and a giant-corpus run. Ratio is the giant p99 over the small p99; the class
// passes when the giant run holds the absolute ceiling and the ratio stays under
// the tolerance, so a read that is fast on a fixture but slows on a real giant is
// caught even when it is still technically under the ceiling.
type FlatnessVerdict struct {
	Class     budget.Class
	SmallP99  time.Duration
	GiantP99  time.Duration
	Ratio     float64
	Tolerance float64
	Pass      bool
	Reason    string
}

// FlatnessReport is the full flatness verdict across the bounded classes the two
// runs share.
type FlatnessReport struct {
	Verdicts []FlatnessVerdict
}

// Pass reports whether every flatness verdict passed.
func (r FlatnessReport) Pass() bool {
	for _, v := range r.Verdicts {
		if !v.Pass {
			return false
		}
	}
	return true
}

// Failures returns just the flatness verdicts that did not pass.
func (r FlatnessReport) Failures() []FlatnessVerdict {
	var out []FlatnessVerdict
	for _, v := range r.Verdicts {
		if !v.Pass {
			out = append(out, v)
		}
	}
	return out
}

// Flatness compares a small-corpus run to a giant-corpus run and asserts the
// interactive read SLO does not degrade with corpus size. For each bounded class
// measured in both runs, the giant run must still hold the absolute ceiling and
// the giant-over-small p99 ratio must stay under tolerance. The absolute check
// catches a class that broke the ceiling outright; the ratio check catches a
// class that is creeping toward it as the corpus grows, which is the early
// warning the budget's "must not grow with the repository" rule depends on.
func Flatness(small, giant benchload.Result, tolerance float64) FlatnessReport {
	var rep FlatnessReport
	for class, gstat := range giant.Stats {
		ceil := budget.For(class)
		if !ceil.Bounded() || gstat.Count == 0 {
			continue
		}
		sstat, ok := small.Stats[class]
		if !ok || sstat.Count == 0 {
			continue
		}
		v := FlatnessVerdict{
			Class:     class,
			SmallP99:  sstat.P99,
			GiantP99:  gstat.P99,
			Tolerance: tolerance,
			Pass:      true,
		}
		if sstat.P99 > 0 {
			v.Ratio = float64(gstat.P99) / float64(sstat.P99)
		}
		switch {
		case gstat.P99 > ceil.P99:
			v.Pass = false
			v.Reason = fmt.Sprintf("%s: giant p99 %s exceeds the %s ceiling", class, gstat.P99.Round(time.Microsecond), ceil.P99)
		case v.Ratio > tolerance:
			v.Pass = false
			v.Reason = fmt.Sprintf("%s: giant p99 %s is %.1fx the small-corpus %s, over the %.1fx flatness tolerance", class, gstat.P99.Round(time.Microsecond), v.Ratio, sstat.P99.Round(time.Microsecond), tolerance)
		}
		rep.Verdicts = append(rep.Verdicts, v)
	}
	return rep
}
