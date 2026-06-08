package oracle_test

import (
	"context"
	"testing"

	"github.com/tamnd/githome-bench/oracle"
	"github.com/tamnd/githome-bench/setup"
)

// TestRoundTripOracle seeds a synthetic corpus into a live server, then fetches
// every issue through the REST API and verifies number, state, and title
// round-trip identically. This is the machine-checkable form of the ingest
// round-trip oracle (doc 09 section 2.1): the seeded data must survive the
// write path and come back from the read path unchanged.
func TestRoundTripOracle(t *testing.T) {
	ctx := context.Background()
	corpus := setup.SyntheticCorpus("bench", "roundtrip", "main", 20)
	env, err := setup.New(ctx, corpus, setup.BuildSmokeGit())
	if err != nil {
		t.Fatalf("build env: %v", err)
	}
	t.Cleanup(env.Close)

	token, err := env.Server.MintToken(ctx, env.OwnerPK)
	if err != nil {
		t.Fatalf("mint token: %v", err)
	}

	mismatches := oracle.CheckRoundTrip(ctx, env.Server.URL, token,
		corpus.Repo.Owner, corpus.Repo.Name, corpus.Issues)
	for _, m := range mismatches {
		t.Error(m)
	}
	if len(mismatches) == 0 {
		t.Logf("round-trip oracle: all %d issues verified (number, state, title)", len(corpus.Issues))
	}
}
