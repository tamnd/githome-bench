// Package budget encodes the latency budget of Githome real-world doc 10 as
// code, so a benchmark run can be checked against it instead of against a number
// copied into a comment. The budget is stated per operation class, not as one
// flat number, because the headline "every API under 25 ms" is the wrong target:
// a request to walk a 99,848 file tree or stream a whole pull-request diff is
// bounded by the size of its answer, not by any index, and holding it to 25 ms
// would be meaningless. So the 25 ms p99 ceiling applies to the two classes it
// can apply to, point reads and paginated reads, and the bulk and transport
// classes are governed by a cap, a fast first page, and streaming instead.
package budget

import "time"

// Class is one of the four budget classes doc 10 section 1 states the budget
// against. It is coarser than realworld.OpClass on purpose: the budget cares
// about how the cost of a request scales, not about what the request means, and
// several operation classes share the same scaling and therefore the same
// budget.
type Class string

const (
	// PointRead resolves one object by identity: a commit, a ref, a blob's
	// metadata, one issue, one pull request. Its cost is an index seek, so it is
	// held to a fixed ceiling that does not grow with the repository.
	PointRead Class = "point-read"
	// PaginatedRead returns one page of a collection: a page of issues, pull
	// requests, or commits, or a single directory listing. Its cost is the page
	// size, which is fixed, so it carries the same ceiling as a point read.
	PaginatedRead Class = "paginated-read"
	// BulkRead returns an answer whose size is unbounded by anything but the
	// repository: a recursive whole-tree walk, a full pull-request file list, a
	// full commit list, the blame of a huge file. It has no time ceiling; it is
	// governed by a declared cap, a fast first page, and streaming rather than
	// buffering.
	BulkRead Class = "bulk-read"
	// Transport is a git clone, fetch, or push over smart HTTP. It is out of the
	// interactive budget entirely and governed by pack streaming and the bytes on
	// the wire.
	Transport Class = "transport"
)

// Ceiling is the doc 10 latency ceiling for a class. P99 is the ninety-ninth
// percentile a run must stay under; a zero P99 means the class has no time
// ceiling and is checked by other means (cap, first page, streaming) rather than
// by latency.
type Ceiling struct {
	// P99 is the ninety-ninth-percentile ceiling the class must hold, or zero
	// when the class is not bounded by latency.
	P99 time.Duration
}

// Bounded reports whether the class is held to a latency ceiling at all. The
// gate skips a latency assertion for an unbounded class rather than passing it
// vacuously.
func (c Ceiling) Bounded() bool { return c.P99 > 0 }

// interactiveP99 is the single ceiling doc 10 section 1 puts on every
// interactive class: a point or paginated read must answer in under 25 ms at the
// ninety-ninth percentile, and that ceiling must not grow with the repository.
const interactiveP99 = 25 * time.Millisecond

// ceilings is the budget table of doc 10 section 1. Point and paginated reads
// share the interactive ceiling; bulk and transport carry no latency ceiling
// because their cost is the size of the answer, not an index seek.
var ceilings = map[Class]Ceiling{
	PointRead:     {P99: interactiveP99},
	PaginatedRead: {P99: interactiveP99},
	BulkRead:      {},
	Transport:     {},
}

// For returns the ceiling for a class. An unknown class returns a zero ceiling,
// which Bounded reports as unbounded, so an unrecognized class is never held to
// a latency it was not given.
func For(c Class) Ceiling { return ceilings[c] }

// InteractiveP99 is the shared point-and-paginated-read ceiling, exported so a
// report can name the number it is checking against without reaching into the
// table.
func InteractiveP99() time.Duration { return interactiveP99 }
