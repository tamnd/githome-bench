package benchload

import (
	"sort"
	"time"

	"github.com/tamnd/githome-bench/budget"
)

// Sample is one fired operation's measured outcome: the budget class its latency
// counts against, the observed latency, the HTTP status it returned, and any
// transport error. Latency is measured from the operation's intended arrival
// time, not from when the request was actually sent, so a server that cannot
// keep up shows the queueing delay rather than hiding it. That is the
// coordinated-omission correction the open model exists to make.
type Sample struct {
	Class   budget.Class
	Latency time.Duration
	Status  int
	Err     error
}

// ClassStat is the per-class summary of a run: how many operations of the class
// were measured, how many failed at the transport level or returned a non-2xx
// status, and the latency percentiles. The percentiles are nearest-rank over the
// measured samples, which is the percentile a fixed-rate SLO is stated against.
type ClassStat struct {
	Class    budget.Class
	Count    int
	Errors   int
	NonOK    int
	P50      time.Duration
	P95      time.Duration
	P99      time.Duration
	Max      time.Duration
}

// Result is the outcome of a run grouped by budget class. Warmup samples are
// already excluded; every sample counted here is from the steady-state window.
type Result struct {
	Stats map[budget.Class]ClassStat
}

// summarize turns the raw steady-state samples into per-class statistics. A
// sample with a transport error counts toward Errors and is excluded from the
// latency percentiles, because a connection that never completed has no honest
// latency to report; counting it as either fast or slow would distort the
// percentile.
func summarize(samples []Sample) Result {
	byClass := map[budget.Class][]Sample{}
	for _, s := range samples {
		byClass[s.Class] = append(byClass[s.Class], s)
	}
	out := Result{Stats: make(map[budget.Class]ClassStat, len(byClass))}
	for class, group := range byClass {
		stat := ClassStat{Class: class, Count: len(group)}
		lat := make([]time.Duration, 0, len(group))
		for _, s := range group {
			if s.Err != nil {
				stat.Errors++
				continue
			}
			if s.Status >= 400 {
				stat.NonOK++
			}
			lat = append(lat, s.Latency)
		}
		sort.Slice(lat, func(i, j int) bool { return lat[i] < lat[j] })
		stat.P50 = percentile(lat, 0.50)
		stat.P95 = percentile(lat, 0.95)
		stat.P99 = percentile(lat, 0.99)
		if n := len(lat); n > 0 {
			stat.Max = lat[n-1]
		}
		out.Stats[class] = stat
	}
	return out
}

// percentile returns the nearest-rank pth percentile of an ascending-sorted
// slice. The rank is ceil(p*n), so p99 of 100 samples is the 99th value and p99
// of a single sample is that sample. An empty slice has no percentile and
// returns zero.
func percentile(sorted []time.Duration, p float64) time.Duration {
	n := len(sorted)
	if n == 0 {
		return 0
	}
	rank := int(float64(n)*p + 0.999999)
	if rank < 1 {
		rank = 1
	}
	if rank > n {
		rank = n
	}
	return sorted[rank-1]
}
