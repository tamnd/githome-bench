package oracle

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"

	"github.com/tamnd/githome/jsondiff"
	"github.com/tamnd/githome/realworld"
)

// DifferResult is the outcome of comparing Githome's responses against captured
// github.com golden responses across a sampled number range.
type DifferResult struct {
	Checked int
	Diffs   []jsondiff.Diff
}

// Pass returns true when no field-level diff was found.
func (r DifferResult) Pass() bool { return len(r.Diffs) == 0 }

func (r DifferResult) String() string {
	if r.Pass() {
		return fmt.Sprintf("differ oracle: %d responses checked, all clean", r.Checked)
	}
	return fmt.Sprintf("differ oracle: %d responses checked, %d diffs found", r.Checked, len(r.Diffs))
}

// capturedResponse is one golden response loaded from a snapshot directory.
type capturedResponse struct {
	Kind   realworld.CaptureKind `json:"kind"`
	Number int64                 `json:"number"`
	Body   json.RawMessage       `json:"body"`
}

// CheckDiffer loads captured golden responses from snapshotDir and compares
// each against what the running server returns. The comparison uses jsondiff,
// which checks structure, types, and the values the GitHub contract specifies
// while ignoring instance-specific fields (ids, timestamps, rate-limit headers).
// snapshotDir must contain a captures/ subdirectory under the per-repo path
// (repo/{owner}/{name}/captures/*.json).
//
// This is the real-world sharpening of the conformance differ (doc 09 section
// 1): it compares against actual github.com bytes, not another Githome instance.
// It is only meaningful when the server has been seeded with a real corpus that
// was exported from the same github.com state as the captures.
func CheckDiffer(ctx context.Context, snapshotDir, baseURL, token, owner, name string) (DifferResult, error) {
	capturesDir := filepath.Join(snapshotDir, "repo", owner, name, "captures")
	entries, err := os.ReadDir(capturesDir)
	if os.IsNotExist(err) {
		return DifferResult{}, fmt.Errorf("captures dir not found: %s", capturesDir)
	}
	if err != nil {
		return DifferResult{}, fmt.Errorf("read captures dir: %w", err)
	}

	client := &http.Client{}
	var result DifferResult
	for _, e := range entries {
		if e.IsDir() || filepath.Ext(e.Name()) != ".json" {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(capturesDir, e.Name()))
		if err != nil {
			return result, fmt.Errorf("read capture %s: %w", e.Name(), err)
		}
		var cap capturedResponse
		if err := json.Unmarshal(raw, &cap); err != nil {
			return result, fmt.Errorf("decode capture %s: %w", e.Name(), err)
		}

		url := captureURL(baseURL, owner, name, cap)
		if url == "" {
			continue
		}
		got, err := fetchBody(ctx, client, url, token)
		if err != nil {
			return result, fmt.Errorf("fetch %s: %w", url, err)
		}

		opt := jsondiff.Default(baseURL)
		diffs := jsondiff.Compare(cap.Body, got, opt)
		result.Checked++
		result.Diffs = append(result.Diffs, diffs...)
	}
	return result, nil
}

func captureURL(baseURL, owner, name string, cap capturedResponse) string {
	nwo := owner + "/" + name
	switch cap.Kind {
	case realworld.CaptureIssue:
		return fmt.Sprintf("%s/repos/%s/issues/%d", baseURL, nwo, cap.Number)
	case realworld.CapturePull:
		return fmt.Sprintf("%s/repos/%s/pulls/%d", baseURL, nwo, cap.Number)
	case realworld.CaptureTimeline:
		return fmt.Sprintf("%s/repos/%s/issues/%d/timeline", baseURL, nwo, cap.Number)
	case realworld.CaptureReview:
		return fmt.Sprintf("%s/repos/%s/pulls/%d/reviews", baseURL, nwo, cap.Number)
	case realworld.CaptureStatus:
		return "" // status needs the head SHA, not the PR number; skip for now
	default:
		return ""
	}
}

func fetchBody(ctx context.Context, client *http.Client, url, token string) (json.RawMessage, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "token "+token)
	req.Header.Set("Accept", "application/vnd.github+json")

	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("status %d", resp.StatusCode)
	}
	return json.RawMessage(body), nil
}
