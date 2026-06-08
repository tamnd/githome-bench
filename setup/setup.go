// Package setup builds a seeded, served benchmark environment from a corpus and
// a way to fill the git store. It is the glue the gates and the command share:
// open a store, seed the metadata through the githome realworld seeder, put git
// content in place, resolve the real ids the workload will address, and stand up
// the in-process server over all of it. The two environments the series needs,
// the small smoke corpus and a real giant, differ only in the corpus they seed
// and the git content they fill, so both come through one path here.
package setup

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/tamnd/githome-bench/server"
	"github.com/tamnd/githome-bench/workload"
	"github.com/tamnd/githome/git"
	"github.com/tamnd/githome/realworld"
	"github.com/tamnd/githome/store"
)

// GitFiller puts git content into the bare repository directory dir, which the
// store has resolved for the seeded repo's pk. A filler either builds a small
// repository from scratch or clones a real one; either way, when it returns the
// directory must be a bare repository the store can open.
type GitFiller func(dir string) error

// Env is a seeded, served environment ready to load. Server is the running
// in-process Githome; Targets are the real ids the workload addresses; RepoPK is
// the seeded repository's primary key; OwnerPK is the seeded owner's user pk
// (the caller needs it to mint tokens for write operations). Close releases the
// listener, the store, and the temporary directories.
type Env struct {
	Server  *server.Server
	Targets workload.Targets
	RepoPK  int64
	OwnerPK int64

	closers []func()
}

// Close releases everything the environment holds, in reverse order of
// acquisition, so the server stops before its store closes and the temporary
// directories are removed last.
func (e *Env) Close() {
	for i := len(e.closers) - 1; i >= 0; i-- {
		e.closers[i]()
	}
}

// New seeds corpus into a fresh store, fills the repo's git content with fill,
// resolves the ids the workload will address, and stands up the server. The
// corpus owner and name name the served repository; the filler decides what git
// history it carries. A failure at any step closes whatever was already opened
// before returning, so a caller never leaks a half-built environment.
func New(ctx context.Context, corpus *realworld.Corpus, fill GitFiller) (*Env, error) {
	env := &Env{}
	fail := func(err error) (*Env, error) {
		env.Close()
		return nil, err
	}

	dir, err := os.MkdirTemp("", "githome-bench-*")
	if err != nil {
		return nil, err
	}
	env.closers = append(env.closers, func() { _ = os.RemoveAll(dir) })

	st, err := store.Open(ctx, "sqlite://"+filepath.Join(dir, "githome.db"))
	if err != nil {
		return fail(fmt.Errorf("open store: %w", err))
	}
	env.closers = append(env.closers, func() { _ = st.Close() })
	if err := st.Migrate(ctx); err != nil {
		return fail(fmt.Errorf("migrate: %w", err))
	}

	res, err := realworld.SeedCorpus(ctx, st, corpus, realworld.ReactorPool{})
	if err != nil {
		return fail(fmt.Errorf("seed corpus: %w", err))
	}
	env.RepoPK = res.RepoPK
	owner, err := st.UserByLogin(ctx, corpus.Repo.Owner)
	if err != nil {
		return fail(fmt.Errorf("resolve owner %q: %w", corpus.Repo.Owner, err))
	}
	env.OwnerPK = owner.PK

	gitStore := git.NewStore(filepath.Join(dir, "repos"))
	repoDir := gitStore.Dir(res.RepoPK)
	if err := os.MkdirAll(filepath.Dir(repoDir), 0o755); err != nil {
		return fail(fmt.Errorf("mkdir git shard: %w", err))
	}
	if err := fill(repoDir); err != nil {
		return fail(fmt.Errorf("fill git content: %w", err))
	}

	targets, err := resolveTargets(corpus, gitStore, res.RepoPK)
	if err != nil {
		return fail(fmt.Errorf("resolve targets: %w", err))
	}

	srv := server.New(st, gitStore)
	env.closers = append(env.closers, srv.Close)
	env.Server = srv
	env.Targets = targets
	return env, nil
}

// resolveTargets reads the seeded repo's git head and picks one real file at it,
// then assembles the addressable subjects from the corpus issue numbers and that
// git state. It opens the repo through the same store the server uses, so the
// commit and file it picks are exactly the ones a request will resolve.
func resolveTargets(corpus *realworld.Corpus, gitStore *git.Store, pk int64) (workload.Targets, error) {
	repo, err := gitStore.Open(pk)
	if err != nil {
		return workload.Targets{}, fmt.Errorf("open git repo: %w", err)
	}
	head, err := repo.HEAD()
	if err != nil {
		return workload.Targets{}, fmt.Errorf("head: %w", err)
	}
	file, err := firstFileAt(repo, head.Commit)
	if err != nil {
		return workload.Targets{}, err
	}

	var issueNums, pullNums []int64
	for _, iss := range corpus.Issues {
		issueNums = append(issueNums, iss.Number)
	}
	for _, pr := range corpus.PullRequests {
		pullNums = append(pullNums, pr.Number)
	}
	return workload.Targets{
		Owner:        corpus.Repo.Owner,
		Name:         corpus.Repo.Name,
		IssueNumbers: issueNums,
		PullNumbers:  pullNums,
		Ref:          "HEAD",
		CommitSHA:    head.Commit,
		FilePath:     file,
	}, nil
}

// firstFileAt returns the path of the first blob in the commit's tree, the file
// the contents point read will fetch. It walks the tree non-recursively first
// and descends into the first subtree only if the root holds no file, so a repo
// whose root is all directories still yields a file without walking the whole
// history.
func firstFileAt(repo *git.Repo, commit string) (string, error) {
	tree, err := repo.Tree(commit, true)
	if err != nil {
		return "", fmt.Errorf("tree: %w", err)
	}
	for _, e := range tree.Entries {
		if e.Type == git.ObjectBlob {
			return e.Path, nil
		}
	}
	return "", fmt.Errorf("no file found at %s", commit)
}

// userEpoch is the fixed timestamp the synthetic corpora stamp their rows with,
// so a seeded corpus is byte-identical run to run. It matches the seeder's own
// epoch in spirit: a fixed instant, not the wall clock.
var userEpoch = time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)

// CloneBare returns a filler that makes a local bare clone of src into the repo
// directory. --local hardlinks the object database, so cloning even a multi-
// gigabyte history into the store stays cheap, and --bare matches how the server
// stores repositories.
func CloneBare(src string) GitFiller {
	return func(dir string) error {
		out, err := exec.Command("git", "clone", "--bare", "--local", src, dir).CombinedOutput()
		if err != nil {
			return fmt.Errorf("bare clone %s: %w\n%s", src, err, out)
		}
		return nil
	}
}

// BuildSmokeGit returns a filler that builds a small repository from scratch: a
// working tree with a handful of files across two directories, one commit, then
// a bare clone into the store directory. It gives the smoke gate real git
// objects to read without depending on any repository being present on the
// machine.
func BuildSmokeGit() GitFiller {
	return func(dir string) error {
		work, err := os.MkdirTemp("", "githome-bench-smoke-work-*")
		if err != nil {
			return err
		}
		defer func() { _ = os.RemoveAll(work) }()

		files := map[string]string{
			"README.md":     "# bench smoke corpus\n\nA small repository for the smoke gate.\n",
			"main.go":       "package main\n\nfunc main() {}\n",
			"docs/guide.md": "# Guide\n\nSome documentation text.\n",
			"docs/spec.md":  "# Spec\n\nMore documentation text.\n",
			"src/lib.go":    "package src\n\n// Lib is a placeholder.\nfunc Lib() {}\n",
		}
		for rel, body := range files {
			full := filepath.Join(work, rel)
			if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
				return err
			}
			if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
				return err
			}
		}
		run := func(args ...string) error {
			cmd := exec.Command("git", args...)
			cmd.Dir = work
			cmd.Env = append(os.Environ(),
				"GIT_AUTHOR_NAME=bench", "GIT_AUTHOR_EMAIL=bench@bench.internal",
				"GIT_COMMITTER_NAME=bench", "GIT_COMMITTER_EMAIL=bench@bench.internal",
				"GIT_AUTHOR_DATE=2020-01-01T00:00:00Z", "GIT_COMMITTER_DATE=2020-01-01T00:00:00Z",
			)
			if out, err := cmd.CombinedOutput(); err != nil {
				return fmt.Errorf("git %v: %w\n%s", args, err, out)
			}
			return nil
		}
		for _, args := range [][]string{
			{"init", "-q", "-b", "master"},
			{"add", "-A"},
			{"commit", "-q", "-m", "seed the smoke corpus"},
		} {
			if err := run(args...); err != nil {
				return err
			}
		}
		out, err := exec.Command("git", "clone", "--bare", "--local", work, dir).CombinedOutput()
		if err != nil {
			return fmt.Errorf("bare clone smoke work tree: %w\n%s", err, out)
		}
		return nil
	}
}
