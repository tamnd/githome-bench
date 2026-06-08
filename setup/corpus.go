package setup

import (
	"fmt"
	"time"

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

// CorpusWithPRs builds a corpus of nIssues issues and nPRs pull requests,
// numbered from nIssues+1 upward, authored by the repo owner. It is used for
// the write-heavy and review-heavy gates that need both issue and PR rows to
// exercise the full write path, the number allocator at depth, and the PR
// metadata assembly.
func CorpusWithPRs(owner, name, branch string, nIssues, nPRs int) *realworld.Corpus {
	c := SyntheticCorpus(owner, name, branch, nIssues)
	for i := 1; i <= nPRs; i++ {
		n := int64(nIssues + i)
		c.Issues = append(c.Issues, realworld.Issue{
			Number:        n,
			IsPullRequest: true,
			Title:         fmt.Sprintf("Synthetic PR %d", i),
			Body:          fmt.Sprintf("Body of synthetic PR %d.", i),
			State:         "open",
			Author:        owner,
			CreatedAt:     userEpoch,
			UpdatedAt:     userEpoch,
		})
		c.PullRequests = append(c.PullRequests, realworld.PullRequest{
			Number:  n,
			BaseRef: branch,
			HeadRef: fmt.Sprintf("feature/%d", i),
			HeadSHA: fmt.Sprintf("%040d", i),
		})
	}
	return c
}

// CorpusWithTimeline builds a corpus with nIssues issues that each carry
// eventsPerIssue synthetic timeline events (labeled, labeled, unlabeled, ...
// cycling the common event types). It is the kubernetes-style corpus: high
// event amplification per issue, which stresses the events table and the
// event+job batch write path.
func CorpusWithTimeline(owner, name, branch string, nIssues, eventsPerIssue int) *realworld.Corpus {
	c := SyntheticCorpus(owner, name, branch, nIssues)
	eventTypes := []string{"labeled", "unlabeled", "assigned", "closed", "reopened"}
	var id int64
	base := userEpoch
	for i := 1; i <= nIssues; i++ {
		for j := 0; j < eventsPerIssue; j++ {
			id++
			c.TimelineEvents = append(c.TimelineEvents, realworld.TimelineEvent{
				ID:          id,
				IssueNumber: int64(i),
				EventType:   eventTypes[j%len(eventTypes)],
				Actor:       owner,
				CreatedAt:   base.Add(time.Duration(id) * time.Second),
				LabelName:   fmt.Sprintf("label-%d", j%5),
				LabelColor:  "0075ca",
			})
		}
	}
	return c
}

// CorpusWithReviews builds a corpus with nIssues issues and nPRs pull requests
// that each carry one synthetic review with commentsPerReview inline review
// comments. It is the rust-style corpus: review-dense, which stresses the
// review-comment thread reassembly and the diff-position assembly paths.
func CorpusWithReviews(owner, name, branch string, nIssues, nPRs, commentsPerReview int) *realworld.Corpus {
	c := CorpusWithPRs(owner, name, branch, nIssues, nPRs)
	var reviewID, commentID int64
	line := int64(10)
	for i := 1; i <= nPRs; i++ {
		prNumber := int64(nIssues + i)
		reviewID++
		submitted := userEpoch
		c.Reviews = append(c.Reviews, realworld.Review{
			ID:          reviewID,
			PRNumber:    prNumber,
			Author:      owner,
			State:       "COMMENTED",
			Body:        fmt.Sprintf("Review for PR %d.", i),
			SubmittedAt: &submitted,
			CommitID:    fmt.Sprintf("%040d", i),
		})
		for k := 0; k < commentsPerReview; k++ {
			commentID++
			l := line + int64(k)
			c.ReviewComments = append(c.ReviewComments, realworld.ReviewComment{
				ID:        commentID,
				PRNumber:  prNumber,
				ReviewID:  reviewID,
				Author:    owner,
				Body:      fmt.Sprintf("Review comment %d on PR %d.", k+1, i),
				Path:      fmt.Sprintf("src/file%d.go", i%5),
				Line:      &l,
				Side:      "RIGHT",
				DiffHunk:  fmt.Sprintf("@@ -1,3 +1,4 @@\n line\n+new\n line"),
				CreatedAt: userEpoch,
				UpdatedAt: userEpoch,
			})
		}
	}
	return c
}

// CorpusWithStatuses builds a corpus with nIssues issues and nPRs pull
// requests, each PR's head SHA carrying nContexts commit status contexts.
// It is the kubernetes-style corpus for the commit-status rollup stressor:
// many contexts per head SHA, which exercises the combined-status query path.
func CorpusWithStatuses(owner, name, branch string, nIssues, nPRs, nContexts int) *realworld.Corpus {
	c := CorpusWithPRs(owner, name, branch, nIssues, nPRs)
	states := []string{"success", "failure", "pending"}
	for i, pr := range c.PullRequests {
		for k := 0; k < nContexts; k++ {
			c.CommitStatuses = append(c.CommitStatuses, realworld.CommitStatus{
				SHA:         pr.HeadSHA,
				Context:     fmt.Sprintf("ci/job-%d", k),
				State:       states[(i+k)%len(states)],
				Description: fmt.Sprintf("Job %d result for PR %d.", k, pr.Number),
				CreatedAt:   userEpoch,
			})
		}
	}
	return c
}
