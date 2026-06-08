package benchload

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tamnd/githome-bench/budget"
)

func TestPercentileNearestRank(t *testing.T) {
	xs := make([]time.Duration, 100)
	for i := range xs {
		xs[i] = time.Duration(i+1) * time.Millisecond // 1ms .. 100ms ascending
	}
	cases := []struct {
		p    float64
		want time.Duration
	}{
		{0.50, 50 * time.Millisecond},
		{0.95, 95 * time.Millisecond},
		{0.99, 99 * time.Millisecond},
	}
	for _, c := range cases {
		if got := percentile(xs, c.p); got != c.want {
			t.Errorf("percentile(%.2f) = %s, want %s", c.p, got, c.want)
		}
	}
	if got := percentile(nil, 0.99); got != 0 {
		t.Errorf("percentile of empty = %s, want 0", got)
	}
	one := []time.Duration{7 * time.Millisecond}
	if got := percentile(one, 0.99); got != 7*time.Millisecond {
		t.Errorf("p99 of one sample = %s, want 7ms", got)
	}
}

func TestSummarizeExcludesTransportErrorsFromPercentiles(t *testing.T) {
	samples := []Sample{
		{Class: budget.PointRead, Latency: 5 * time.Millisecond, Status: 200},
		{Class: budget.PointRead, Latency: 9 * time.Millisecond, Status: 200},
		{Class: budget.PointRead, Err: context.DeadlineExceeded},
		{Class: budget.PointRead, Latency: 1 * time.Millisecond, Status: 500},
	}
	res := summarize(samples)
	stat := res.Stats[budget.PointRead]
	if stat.Count != 4 {
		t.Errorf("Count = %d, want 4", stat.Count)
	}
	if stat.Errors != 1 {
		t.Errorf("Errors = %d, want 1", stat.Errors)
	}
	if stat.NonOK != 1 {
		t.Errorf("NonOK = %d, want 1", stat.NonOK)
	}
	// The errored sample carries no latency, so the percentile is over the three
	// that completed: 1ms, 5ms, 9ms.
	if stat.Max != 9*time.Millisecond {
		t.Errorf("Max = %s, want 9ms", stat.Max)
	}
}

func TestRunFiresEveryOpAndExcludesWarmup(t *testing.T) {
	var hits int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt64(&hits, 1)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	dt := 2 * time.Millisecond
	var ops []Op
	for i := 0; i < 50; i++ {
		ops = append(ops, Op{
			Offset: time.Duration(i) * dt,
			Class:  budget.PointRead,
			Build: func(base string) (*http.Request, error) {
				return http.NewRequest(http.MethodGet, base+"/x", nil)
			},
		})
	}
	warmup := 10 * dt // first 10 ops are warmup
	res := Run(context.Background(), srv.URL, ops, Options{Warmup: warmup})

	if got := atomic.LoadInt64(&hits); got != 50 {
		t.Errorf("server saw %d requests, want all 50 fired (warmup included)", got)
	}
	stat := res.Stats[budget.PointRead]
	if stat.Count != 40 {
		t.Errorf("measured %d ops, want 40 (50 minus 10 warmup)", stat.Count)
	}
	if stat.Errors != 0 {
		t.Errorf("Errors = %d, want 0", stat.Errors)
	}
}
