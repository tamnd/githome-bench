package oracle_test

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/tamnd/githome-bench/oracle"
	"github.com/tamnd/githome-bench/setup"
	"github.com/tamnd/githome/realworld"
)

// TestDifferOracle loads captured github.com golden responses from a snapshot
// directory and compares each against the running Githome server. The server is
// seeded from the same snapshot, so every fetched response should match the
// golden byte-for-byte on the fields the GitHub contract specifies.
//
// Set GITHOME_BENCH_SNAPSHOT_DIR to the path written by the Stage A exporter
// and GITHOME_BENCH_REPO to the owner/name of the repo in the snapshot (e.g.
// "torvalds/linux"). Optionally set GITHOME_BENCH_GITREPO to a bare clone of
// the repo so git reads serve real objects. This test is env-gated and never
// runs in per-PR CI; it is part of the nightly RW-meta tier (doc 09 section 4).
func TestDifferOracle(t *testing.T) {
	snapshotDir := os.Getenv("GITHOME_BENCH_SNAPSHOT_DIR")
	if snapshotDir == "" {
		t.Skip("set GITHOME_BENCH_SNAPSHOT_DIR=<path> and GITHOME_BENCH_REPO=owner/name to run the differ oracle")
	}
	nwo := os.Getenv("GITHOME_BENCH_REPO")
	if nwo == "" {
		t.Skip("GITHOME_BENCH_REPO not set (e.g. torvalds/linux)")
	}
	parts := strings.SplitN(nwo, "/", 2)
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		t.Fatalf("GITHOME_BENCH_REPO %q is not owner/name", nwo)
	}
	ref := realworld.RepoRef{Owner: parts[0], Name: parts[1]}

	ctx := context.Background()
	corpus, err := realworld.ReadCorpus(snapshotDir, ref)
	if err != nil {
		t.Fatalf("read corpus: %v", err)
	}

	// Use a real git repo if available; fall back to the smoke git so the oracle
	// can check metadata correctness even when the git mirror is absent.
	gitDir := os.Getenv("GITHOME_BENCH_GITREPO")
	var fill setup.GitFiller
	if gitDir != "" {
		fill = setup.CloneBare(gitDir)
	} else {
		fill = setup.BuildSmokeGit()
		t.Log("GITHOME_BENCH_GITREPO not set; serving smoke git (git reads may return stub objects)")
	}

	env, err := setup.New(ctx, corpus, fill)
	if err != nil {
		t.Fatalf("build env: %v", err)
	}
	t.Cleanup(env.Close)

	token, err := env.Server.MintToken(ctx, env.OwnerPK)
	if err != nil {
		t.Fatalf("mint token: %v", err)
	}

	res, err := oracle.CheckDiffer(ctx, snapshotDir, env.Server.URL, token, ref.Owner, ref.Name)
	if err != nil {
		t.Fatalf("differ: %v", err)
	}
	t.Log(res)
	for _, d := range res.Diffs {
		t.Errorf("diff at %s: %s: got %q, want %q", d.Path, d.Kind, d.Got, d.Want)
	}
	if res.Checked == 0 {
		t.Error("differ checked zero responses; snapshot captures may be missing")
	}
}
