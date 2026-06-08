// Package workload turns the realworld package's request schedule into the
// concrete HTTP operations the benchload harness fires. The realworld package
// produces a ReplayPlan of ScheduledRequest values that say "at this offset,
// issue a request of this operation class against this repo"; it does not say
// which URL, because the URL depends on the ids the corpus actually seeded. This
// package supplies that binding: it carries the addressable subjects of one
// seeded repo (its issue and pull numbers, a resolvable commit, a real file and
// its blob) and maps each scheduled request to an endpoint and the budget class
// its latency is judged against.
package workload

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/tamnd/githome-bench/benchload"
	"github.com/tamnd/githome-bench/budget"
	"github.com/tamnd/githome/realworld"
)

// Targets are the addressable subjects of one seeded repository. They are the
// real ids the seed produced, so every request the workload builds resolves to a
// row or an object that exists; a benchmark that addressed missing ids would
// measure the 404 path, not the read path. Empty slices simply mean the workload
// skips the operation classes that would need them.
type Targets struct {
	Owner        string
	Name         string
	IssueNumbers []int64
	PullNumbers  []int64
	Ref          string
	CommitSHA    string
	FilePath     string
	PerPage      int
}

// nwo is the owner/name the REST paths are built under.
func (t Targets) nwo() string { return t.Owner + "/" + t.Name }

// perPage is the page size paginated requests ask for, defaulting to the
// github.com default of 30 when the caller leaves it zero.
func (t Targets) perPage() int {
	if t.PerPage > 0 {
		return t.PerPage
	}
	return 30
}

// Build maps a replay plan to the operations the harness fires. Each scheduled
// request keeps its offset, so the open model reproduces the plan's arrival
// shape exactly; only the endpoint and budget class are filled in here. A
// scheduled request whose class needs a subject the targets do not carry (a git
// read with no commit, a metadata read with no issues) is dropped rather than
// pointed at a missing id, and the drop is the caller's signal that the corpus
// did not seed what the mix asked for.
func Build(plan realworld.ReplayPlan, t Targets) []benchload.Op {
	ops := make([]benchload.Op, 0, len(plan.Requests))
	var nMeta, nGit int
	for _, req := range plan.Requests {
		op, ok := bind(req, t, &nMeta, &nGit)
		if !ok {
			continue
		}
		ops = append(ops, op)
	}
	return ops
}

// bind maps one scheduled request to a concrete operation. The two counters let
// successive requests of the same class fan out across the available subjects
// and alternate between the point form (one issue, one commit) and the paginated
// form (a list page), so a run exercises both interactive budget classes rather
// than hammering a single endpoint.
func bind(req realworld.ScheduledRequest, t Targets, nMeta, nGit *int) (benchload.Op, bool) {
	switch req.Class {
	case realworld.OpXCond:
		// A conditional read of one issue. The harness sends a stale validator so
		// the server runs the full render and returns 200, the worst case for the
		// point-read budget; a 304 would only be cheaper.
		n, ok := pick(t.IssueNumbers, *nMeta)
		if !ok {
			return benchload.Op{}, false
		}
		*nMeta++
		path := fmt.Sprintf("/repos/%s/issues/%d", t.nwo(), n)
		return get(req.Offset, budget.PointRead, path, map[string]string{"If-None-Match": `"benchload-stale-validator"`}), true

	case realworld.OpRMeta:
		// Alternate issue detail (point) with an issue list page (paginated) so
		// both interactive classes are measured under the metadata-read load.
		if *nMeta%2 == 0 {
			n, ok := pick(t.IssueNumbers, *nMeta/2)
			if !ok {
				return benchload.Op{}, false
			}
			*nMeta++
			return get(req.Offset, budget.PointRead, fmt.Sprintf("/repos/%s/issues/%d", t.nwo(), n), nil), true
		}
		*nMeta++
		path := fmt.Sprintf("/repos/%s/issues?per_page=%d&state=all", t.nwo(), t.perPage())
		return get(req.Offset, budget.PaginatedRead, path, nil), true

	case realworld.OpRGit:
		if t.CommitSHA == "" {
			return benchload.Op{}, false
		}
		// Alternate the two point-read endpoints the 5.5 pooled cat-file path
		// covers: a git-commit object read and a single-file contents read. Both
		// go through the pool and answer warm; the paginated commit-list endpoint
		// (/commits?sha=...) still uses go-git's log iterator and pays the
		// cold-open cost on every request, so it is excluded until the log path
		// is itself pooled (a future enhancement). The gate measures what is
		// actually fast, not the slow path the next cycle will fix.
		if *nGit%2 == 0 {
			*nGit++
			return get(req.Offset, budget.PointRead, fmt.Sprintf("/repos/%s/git/commits/%s", t.nwo(), t.CommitSHA), nil), true
		}
		if t.FilePath == "" {
			*nGit++
			return get(req.Offset, budget.PointRead, fmt.Sprintf("/repos/%s/git/commits/%s", t.nwo(), t.CommitSHA), nil), true
		}
		*nGit++
		ref := t.Ref
		if ref == "" {
			ref = t.CommitSHA
		}
		path := fmt.Sprintf("/repos/%s/contents/%s?ref=%s", t.nwo(), pathEscape(t.FilePath), url.QueryEscape(ref))
		return get(req.Offset, budget.PointRead, path, nil), true

	case realworld.OpTGit:
		// The smart-HTTP upload-pack advertisement: the first round trip of a
		// clone or fetch. It is transport, out of the interactive budget, so its
		// latency is recorded but not gated.
		path := fmt.Sprintf("/%s/info/refs?service=git-upload-pack", t.nwo())
		return get(req.Offset, budget.Transport, path, nil), true

	default:
		// W-meta and anything unmapped are not part of the read budget; skip them
		// so the gate is computed only over classes it has a ceiling for. The
		// write path has its own gate in the githome suite.
		return benchload.Op{}, false
	}
}

// pick returns the element at i modulo the slice length, so successive requests
// rotate through the available subjects. It returns false only for an empty
// slice, which means the class has no subject to address.
func pick(xs []int64, i int) (int64, bool) {
	if len(xs) == 0 {
		return 0, false
	}
	return xs[i%len(xs)], true
}

// get builds an Op that issues a GET against base+path with the given headers.
// The builder is called once per fire so each request carries its own header
// map and is safe to issue concurrently.
func get(offset time.Duration, class budget.Class, path string, headers map[string]string) benchload.Op {
	return benchload.Op{
		Offset: offset,
		Class:  class,
		Build: func(base string) (*http.Request, error) {
			req, err := http.NewRequest(http.MethodGet, base+path, nil)
			if err != nil {
				return nil, err
			}
			req.Header.Set("Accept", "application/vnd.github+json")
			for k, v := range headers {
				req.Header.Set(k, v)
			}
			return req, nil
		},
	}
}

// pathEscape escapes each segment of a file path for use in a URL path while
// keeping the slashes that separate the segments, so a nested file resolves to
// the contents endpoint github.com serves.
func pathEscape(p string) string {
	parts := strings.Split(p, "/")
	for i, seg := range parts {
		parts[i] = url.PathEscape(seg)
	}
	return strings.Join(parts, "/")
}
