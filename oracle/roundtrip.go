// Package oracle provides the three correctness oracles the real-world test
// plan requires:
//
//   - The round-trip oracle verifies that every seeded issue's number, state,
//     and title round-trips faithfully through the REST API, which is the
//     machine-checkable version of "the ingest is faithful" (doc 09 section 2).
//   - The event/job oracle reconciles the events and deliver_event jobs tables
//     after a sequence of live mutations, proving the P9 InsertEventAndJob
//     batch records exactly one job per event (doc 05, doc 09 section 2).
//   - The differ oracle loads captured github.com golden responses from a
//     snapshot directory and compares Githome's output field-by-field, which
//     is the real-world sharpening of the conformance differ (doc 09 section 1).
//     It is env-gated on GITHOME_BENCH_SNAPSHOT_DIR and never runs in per-PR CI.
package oracle

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"

	"github.com/tamnd/githome/realworld"
)

// Mismatch is one field-level discrepancy found by CheckRoundTrip.
type Mismatch struct {
	Number int64
	Field  string
	Got    string
	Want   string
}

func (m Mismatch) Error() string {
	return fmt.Sprintf("issue %d %s: got %q, want %q", m.Number, m.Field, m.Got, m.Want)
}

// CheckRoundTrip fetches every issue in the corpus from the running server and
// verifies that number, state, and title round-trip identically. It is the
// in-process version of the ingest round-trip oracle (doc 09 section 2.1):
// every ingested row's key fields must come back from the API unchanged.
//
// baseURL is the scheme+host the server listens on. token is a PAT that can
// read the repository. A non-200 response for any issue is treated as a
// mismatch.
func CheckRoundTrip(ctx context.Context, baseURL, token, owner, name string, issues []realworld.Issue) []Mismatch {
	client := &http.Client{}
	var mismatches []Mismatch
	for _, want := range issues {
		if want.IsPullRequest {
			continue
		}
		got, err := fetchIssue(ctx, client, baseURL, token, owner, name, want.Number)
		if err != nil {
			mismatches = append(mismatches, Mismatch{
				Number: want.Number,
				Field:  "fetch",
				Got:    err.Error(),
				Want:   "ok",
			})
			continue
		}
		if got.Number != want.Number {
			mismatches = append(mismatches, Mismatch{
				Number: want.Number,
				Field:  "number",
				Got:    fmt.Sprintf("%d", got.Number),
				Want:   fmt.Sprintf("%d", want.Number),
			})
		}
		if got.State != want.State {
			mismatches = append(mismatches, Mismatch{
				Number: want.Number,
				Field:  "state",
				Got:    got.State,
				Want:   want.State,
			})
		}
		if got.Title != want.Title {
			mismatches = append(mismatches, Mismatch{
				Number: want.Number,
				Field:  "title",
				Got:    got.Title,
				Want:   want.Title,
			})
		}
	}
	return mismatches
}

type issueResponse struct {
	Number int64  `json:"number"`
	State  string `json:"state"`
	Title  string `json:"title"`
}

func fetchIssue(ctx context.Context, client *http.Client, baseURL, token, owner, name string, number int64) (issueResponse, error) {
	url := fmt.Sprintf("%s/repos/%s/%s/issues/%d", baseURL, owner, name, number)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return issueResponse{}, err
	}
	req.Header.Set("Authorization", "token "+token)
	req.Header.Set("Accept", "application/vnd.github+json")

	resp, err := client.Do(req)
	if err != nil {
		return issueResponse{}, err
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return issueResponse{}, err
	}
	if resp.StatusCode != http.StatusOK {
		return issueResponse{}, fmt.Errorf("status %d: %s", resp.StatusCode, body)
	}

	var iss issueResponse
	if err := json.Unmarshal(body, &iss); err != nil {
		return issueResponse{}, fmt.Errorf("decode: %w", err)
	}
	return iss, nil
}
