package oracle

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/tamnd/githome/store"
)

// EventJobResult is the outcome of a reconciliation run over the events and
// jobs tables. It reports the counts, any delta (mismatch), and a list of
// orphaned event PKs whose deliver_event job is missing.
type EventJobResult struct {
	// Events is the number of event rows for the repo.
	Events int
	// DeliverJobs is the number of deliver_event jobs in the queue.
	DeliverJobs int
	// Delta is Events - DeliverJobs. Zero means the tables are in sync.
	Delta int
	// Orphaned holds the PKs of event rows for which no matching deliver_event
	// job was found. The check scans the job payloads for each event PK; a
	// missing entry means the fan-out was not enqueued.
	Orphaned []int64
}

// Pass returns true when Delta is zero and no event is orphaned.
func (r EventJobResult) Pass() bool {
	return r.Delta == 0 && len(r.Orphaned) == 0
}

func (r EventJobResult) String() string {
	if r.Pass() {
		return fmt.Sprintf("event/job oracle: %d events, %d deliver_event jobs, reconciled", r.Events, r.DeliverJobs)
	}
	return fmt.Sprintf("event/job oracle: %d events, %d deliver_event jobs, delta=%d, orphaned=%v",
		r.Events, r.DeliverJobs, r.Delta, r.Orphaned)
}

// deliverEventPayload mirrors domain.DeliverEventPayload for payload decoding
// without importing the domain package (which would create a dependency the
// oracle does not otherwise need).
type deliverEventPayload struct {
	EventPK int64 `json:"event_pk"`
}

// CheckEventJobs reconciles the events and jobs tables for a single repository,
// proving the P9 InsertEventAndJob invariant: every event must have exactly one
// deliver_event job enqueued (doc 05 section 3, doc 09 section 2.3). It lists
// all events for repoPK via ListEvents (cap 300) and all jobs via ListJobs,
// then checks counts match and verifies each event PK appears in exactly one
// deliver_event job payload.
//
// For the smoke oracle this is sufficient: the test fires fewer than 300
// mutations and a fresh database carries no prior events. For larger corpora a
// count query would be needed, but for the correctness proof a bounded scan is
// the right tool.
func CheckEventJobs(ctx context.Context, st *store.Store, repoPK int64) (EventJobResult, error) {
	evs, err := st.ListEvents(ctx, store.EventFilter{RepoPK: &repoPK, Limit: 300})
	if err != nil {
		return EventJobResult{}, fmt.Errorf("list events: %w", err)
	}

	jobs, err := st.ListJobs(ctx)
	if err != nil {
		return EventJobResult{}, fmt.Errorf("list jobs: %w", err)
	}

	// Build a set of event PKs that have a matching deliver_event job. The job
	// payload contains event_pk (domain.DeliverEventPayload), so we decode it
	// to find which events are covered.
	deliverJobs := 0
	covered := map[int64]bool{}
	for _, j := range jobs {
		if j.Kind != "deliver_event" {
			continue
		}
		deliverJobs++
		var p deliverEventPayload
		if err := json.Unmarshal([]byte(j.Payload), &p); err == nil && p.EventPK > 0 {
			covered[p.EventPK] = true
		}
	}

	var orphaned []int64
	for _, ev := range evs {
		if !covered[ev.PK] {
			orphaned = append(orphaned, ev.PK)
		}
	}

	res := EventJobResult{
		Events:      len(evs),
		DeliverJobs: deliverJobs,
		Delta:       len(evs) - deliverJobs,
		Orphaned:    orphaned,
	}
	return res, nil
}
