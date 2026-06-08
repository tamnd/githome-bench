// Package benchload is the open-model HTTP load harness the real-world workload
// replay fires through. The realworld package in githome produces a schedule as
// data (a ReplayPlan of ScheduledRequest); this package turns that schedule into
// concrete HTTP requests against a running server and measures how long each one
// takes. It is deliberately the open-model design: arrivals follow the schedule
// independent of how fast the server answers, so a slow server builds a queue
// and that queue shows up in the latency, rather than the harness throttling its
// own offered load and reporting a rosy number the server never actually earned.
package benchload

import (
	"context"
	"net/http"
	"sync"
	"time"

	"github.com/tamnd/githome-bench/budget"
)

// Op is one concrete operation the harness fires: when it should arrive (Offset
// from the start of the run), which budget class its latency counts against, and
// how to build the request against the server's base URL. Build is called once
// per fire so each request gets its own body and headers; it must not share
// mutable state across calls.
type Op struct {
	Offset time.Duration
	Class  budget.Class
	Build  func(base string) (*http.Request, error)
}

// Options tune a run. Client is the HTTP client used for every request; a nil
// client uses a dedicated client with a generous timeout and a connection pool
// large enough that the harness does not serialize on its own transport. Warmup
// discards every operation whose intended arrival falls before it, so the steady
// state is measured without the cold-start of the first connections and the
// server's lazy initialization.
type Options struct {
	Client *http.Client
	Warmup time.Duration
}

// defaultClient is a client sized for load: a large idle-connection pool so the
// harness reuses connections instead of opening one per request, and a timeout
// long enough that a genuinely slow response is recorded as slow rather than
// cut off and miscounted as an error.
func defaultClient() *http.Client {
	tr := &http.Transport{
		MaxIdleConns:        512,
		MaxIdleConnsPerHost: 512,
		MaxConnsPerHost:     512,
		IdleConnTimeout:     30 * time.Second,
	}
	return &http.Client{Transport: tr, Timeout: 60 * time.Second}
}

// Run fires every op against base on the open model and returns the per-class
// latency summary of the steady-state window. Each op is dispatched at its
// intended arrival time regardless of whether earlier ops have completed, so
// in-flight requests overlap exactly as the offered load dictates. Latency is
// measured from the intended arrival, not from the actual send, so dispatcher
// slippage and server queueing both land in the number. The context bounds the
// whole run; cancelling it stops dispatching new ops and lets in-flight ops
// settle before Run returns.
func Run(ctx context.Context, base string, ops []Op, opt Options) Result {
	client := opt.Client
	if client == nil {
		client = defaultClient()
	}

	samples := make([]Sample, len(ops))
	measured := make([]bool, len(ops))
	var wg sync.WaitGroup

	start := time.Now()
	for i, op := range ops {
		target := start.Add(op.Offset)
		if wait := time.Until(target); wait > 0 {
			select {
			case <-time.After(wait):
			case <-ctx.Done():
				goto drain
			}
		}
		if op.Offset < opt.Warmup {
			// Still fire warmup ops so the server is loaded as the schedule
			// intends, but do not record them in the steady-state window.
			wg.Add(1)
			go func(o Op) {
				defer wg.Done()
				req, err := o.Build(base)
				if err != nil {
					return
				}
				resp, err := client.Do(req.WithContext(ctx))
				if err == nil {
					drainAndClose(resp)
				}
			}(op)
			continue
		}
		measured[i] = true
		wg.Add(1)
		go func(idx int, o Op, arrival time.Time) {
			defer wg.Done()
			s := Sample{Class: o.Class}
			req, err := o.Build(base)
			if err != nil {
				s.Err = err
				samples[idx] = s
				return
			}
			resp, err := client.Do(req.WithContext(ctx))
			s.Latency = time.Since(arrival)
			if err != nil {
				s.Err = err
				samples[idx] = s
				return
			}
			s.Status = resp.StatusCode
			drainAndClose(resp)
			samples[idx] = s
		}(i, op, target)
	}

drain:
	wg.Wait()
	steady := samples[:0]
	for i := range samples {
		if measured[i] {
			steady = append(steady, samples[i])
		}
	}
	return summarize(steady)
}

// drainAndClose reads and closes a response body so the connection returns to
// the idle pool for reuse instead of being abandoned, which would force a new
// connection for the next request and distort the latency of a sustained run.
func drainAndClose(resp *http.Response) {
	if resp.Body == nil {
		return
	}
	buf := make([]byte, 32*1024)
	for {
		if _, err := resp.Body.Read(buf); err != nil {
			break
		}
	}
	_ = resp.Body.Close()
}
