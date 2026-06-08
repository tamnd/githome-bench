package setup

import (
	"fmt"

	"github.com/tamnd/githome/realworld"
)

// SmokeCorpus is the tiny metadata corpus of the RW-smoke tier: one repository
// with a dozen issues, enough that the issue detail and issue list endpoints
// both have rows to return without any external data. It pairs with
// BuildSmokeGit, whose git content the workload's git reads address.
func SmokeCorpus() *realworld.Corpus {
	return SyntheticCorpus("bench", "smoke", "master", 12)
}

// SyntheticCorpus builds a corpus of nIssues open issues authored by the repo
// owner, on a repository named owner/name with the given default branch. It
// carries no pull requests, so the seed needs no matching issue rows for them,
// and every issue is authored by the owner, so the only login the seed resolves
// is the owner itself. It is used both for the smoke tier and, at a larger
// issue count, to give a giant git corpus a metadata side to page through.
func SyntheticCorpus(owner, name, branch string, nIssues int) *realworld.Corpus {
	c := &realworld.Corpus{
		Repo: realworld.RepoRef{Owner: owner, Name: name, DefaultBranch: branch},
	}
	for i := 1; i <= nIssues; i++ {
		c.Issues = append(c.Issues, realworld.Issue{
			Number:    int64(i),
			Title:     fmt.Sprintf("Synthetic issue %d", i),
			Body:      fmt.Sprintf("Body of synthetic issue %d for the benchmark corpus.", i),
			State:     "open",
			Author:    owner,
			CreatedAt: userEpoch,
			UpdatedAt: userEpoch,
		})
	}
	return c
}
