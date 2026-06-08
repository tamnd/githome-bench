package oracle_test

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"testing"

	"github.com/tamnd/githome-bench/oracle"
	"github.com/tamnd/githome-bench/setup"
)

// TestEventJobOracle seeds a corpus, fires K issue-creation mutations against
// the live server, then reconciles the events and jobs tables. Each created
// issue must produce exactly one event row and one deliver_event job, with no
// orphaned events. This is the machine-checkable form of the event/fan-out
// oracle (doc 09 section 2.3): the P9 InsertEventAndJob batch must record an
// event and enqueue its deliver_event job atomically.
func TestEventJobOracle(t *testing.T) {
	const K = 20
	ctx := context.Background()

	// Use the kubernetes-style corpus: a write-heavy repo with existing issues
	// so the allocator has depth before the oracle mutations fire.
	corpus := setup.CorpusWithTimeline("kubernetes", "kubernetes", "master", 10, 3)
	env, err := setup.New(ctx, corpus, setup.BuildSmokeGit())
	if err != nil {
		t.Fatalf("build env: %v", err)
	}
	t.Cleanup(env.Close)

	token, err := env.Server.MintToken(ctx, env.OwnerPK)
	if err != nil {
		t.Fatalf("mint token: %v", err)
	}

	// Fire K concurrent issue-creation mutations. Each one should trigger one
	// event insert and one deliver_event job via the P9 InsertEventAndJob path.
	type result struct {
		status int
		err    error
	}
	results := make(chan result, K)
	for i := range K {
		go func(i int) {
			body := fmt.Sprintf(`{"title":"event oracle issue %d"}`, i)
			req, _ := http.NewRequestWithContext(ctx, http.MethodPost,
				env.Server.URL+"/repos/kubernetes/kubernetes/issues",
				bytes.NewBufferString(body))
			req.Header.Set("Authorization", "token "+token)
			req.Header.Set("Content-Type", "application/json")
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				results <- result{err: err}
				return
			}
			_ = resp.Body.Close()
			results <- result{status: resp.StatusCode}
		}(i)
	}
	for range K {
		r := <-results
		if r.err != nil {
			t.Fatalf("mutation: %v", r.err)
		}
		if r.status != http.StatusCreated {
			t.Fatalf("mutation: status %d, want 201", r.status)
		}
	}

	res, err := oracle.CheckEventJobs(ctx, env.Server.Store, env.RepoPK)
	if err != nil {
		t.Fatalf("check event/jobs: %v", err)
	}
	t.Log(res)
	if !res.Pass() {
		t.Errorf("event/job reconciliation failed: %s", res)
	}
	if res.Events < K {
		t.Errorf("expected at least %d events, got %d", K, res.Events)
	}
}
