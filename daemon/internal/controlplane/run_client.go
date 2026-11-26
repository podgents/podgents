package controlplane

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// This file implements the execution scheduling protocol: claim, lease renewal, start,
// inputs, results, reconciliation, and tool authorization.
// All requests are authenticated with machine credentials; responses may carry the run's
// configuration (including sensitive injected values) and must not be logged or forwarded.
// Errors are distinguished by contract code: lease_lost stops progress, attempt_superseded
// discards local results.

func (c *Client) postRun(ctx context.Context, path string, request any, target any) error {
	payload, err := json.Marshal(request)
	if err != nil {
		return err
	}
	return c.doJSON(ctx, http.MethodPost, path, bytes.NewReader(payload), target)
}

// ClaimRun claims a single work item; Lease is nil when there is no work, and Reason explains why.
func (c *Client) ClaimRun(ctx context.Context, request v1.RunClaimRequest) (v1.RunClaimResponse, error) {
	var response v1.RunClaimResponse
	err := c.postRun(ctx, "/api/v1/machines/runs/claim", request, &response)
	return response, err
}

// RenewRunLease renews the lease. On lease_lost the executor must stop making progress.
func (c *Client) RenewRunLease(ctx context.Context, runID string,
	request v1.RunLeaseRenewRequest) (v1.RunLeaseRenewResponse, error) {
	var response v1.RunLeaseRenewResponse
	err := c.postRun(ctx, "/api/v1/machines/runs/"+runID+"/lease", request, &response)
	return response, err
}

// StartRun reports that execution actually started and submits the session/directory continuation result.
func (c *Client) StartRun(ctx context.Context, runID string,
	request v1.RunStartedRequest) (v1.RunStartedResponse, error) {
	var response v1.RunStartedResponse
	err := c.postRun(ctx, "/api/v1/machines/runs/"+runID+"/started", request, &response)
	return response, err
}

// ReportProgress reports a single visible progress update.
func (c *Client) ReportProgress(ctx context.Context, runID string, request v1.RunProgressRequest) error {
	return c.postRun(ctx, "/api/v1/machines/runs/"+runID+"/progress", request, nil)
}

// ListRunInputs returns appended inputs that have not yet been consumed.
func (c *Client) ListRunInputs(ctx context.Context, runID string) ([]v1.RunInput, error) {
	var response []v1.RunInput
	if err := c.doJSON(ctx, http.MethodGet, "/api/v1/machines/runs/"+runID+"/inputs", nil, &response); err != nil {
		return nil, err
	}
	return response, nil
}

// ConsumeRunInput marks an appended input as handled by the current execution.
func (c *Client) ConsumeRunInput(ctx context.Context, runID, workID string) error {
	return c.postRun(ctx, "/api/v1/machines/runs/"+runID+"/inputs/"+workID+"/consumed", nil, nil)
}

// ReportRunResult submits the execution result. Repeated submissions are idempotent.
func (c *Client) ReportRunResult(ctx context.Context, runID string,
	request v1.RunResultRequest) (v1.RunResultResponse, error) {
	var response v1.RunResultResponse
	err := c.postRun(ctx, "/api/v1/machines/runs/"+runID+"/result", request, &response)
	return response, err
}

// ReconcileRun reconciles local state after a reconnect.
func (c *Client) ReconcileRun(ctx context.Context, runID string,
	request v1.RunReconcileRequest) (v1.RunReconcileResponse, error) {
	var response v1.RunReconcileResponse
	err := c.postRun(ctx, "/api/v1/machines/runs/"+runID+"/reconcile", request, &response)
	return response, err
}

// Control checks whether the run has been asked to abort. The executor calls it on the input
// polling tick; it is read-only and does not touch the lease.
func (c *Client) Control(ctx context.Context, runID, attemptID string) (v1.RunControlResponse, error) {
	var response v1.RunControlResponse
	path := "/api/v1/machines/runs/" + runID + "/control"
	if attemptID != "" {
		path += "?attempt_id=" + url.QueryEscape(attemptID)
	}
	if err := c.doJSON(ctx, http.MethodGet, path, nil, &response); err != nil {
		return v1.RunControlResponse{}, err
	}
	return response, nil
}

// OpenAttachment fetches an attachment from this run's context. The caller closes the returned stream.
// The executor writes attachments into the local working directory: images and binaries are both
// handed to tools as local files.
func (c *Client) OpenAttachment(ctx context.Context, runID, fileID string) (io.ReadCloser, string, error) {
	path := "/api/v1/machines/runs/" + runID + "/attachments/" + url.PathEscape(fileID)
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+path, nil)
	if err != nil {
		return nil, "", err
	}
	if c.Token != "" {
		request.Header.Set("Authorization", "Bearer "+c.Token)
	}
	response, err := c.HTTP.Do(request)
	if err != nil {
		return nil, "", fmt.Errorf("download attachment %s: %w", fileID, err)
	}
	if response.StatusCode >= 400 {
		payload, _ := io.ReadAll(io.LimitReader(response.Body, 1<<20))
		_ = response.Body.Close()
		return nil, "", decodeError(response.StatusCode, payload)
	}
	return response.Body, response.Header.Get("Content-Type"), nil
}

// AppendRunLogs uploads runtime log fragments in batches. The server is idempotent on (attempt_id, index).
func (c *Client) AppendRunLogs(ctx context.Context, runID string, request v1.RunLogAppendRequest) error {
	return c.postRun(ctx, "/api/v1/machines/runs/"+runID+"/logs", request, nil)
}

// APIBaseURL is the control-plane address: the executor injects it together with the run
// credentials into tool processes.
func (c *Client) APIBaseURL() string { return c.BaseURL }

// AuthorizeTool performs a real-time authorization check for a single tool request.
func (c *Client) AuthorizeTool(ctx context.Context, runID string,
	request v1.RunToolRequest) (v1.RunToolResponse, error) {
	var response v1.RunToolResponse
	err := c.postRun(ctx, "/api/v1/machines/runs/"+runID+"/tool-requests", request, &response)
	return response, err
}

// ReasonOf returns the contract error's details.reason so the executor can tell recoverable
// failures from unrecoverable ones.
func ReasonOf(err error) string {
	var contractErr *Error
	if errors.As(err, &contractErr) {
		return contractErr.Reason()
	}
	return ""
}

// ErrLeaseLost reports whether the error means the lease has expired.
func ErrLeaseLost(err error) bool {
	var contractErr *Error
	return errors.As(err, &contractErr) && contractErr.Code == v1.ErrLeaseLost
}

// ErrAttemptSuperseded reports whether the error means this attempt was replaced by a new one.
func ErrAttemptSuperseded(err error) bool {
	var contractErr *Error
	return errors.As(err, &contractErr) && contractErr.Code == v1.ErrAttemptSuperseded
}

// IsRejected reports whether the error is a deterministic rejection that retrying will not fix
// (4xx and not retryable). Network errors and 5xx are not rejections; the caller retries them
// with backoff.
func IsRejected(err error) bool {
	var contractErr *Error
	if !errors.As(err, &contractErr) {
		return false
	}
	return contractErr.Status >= 400 && contractErr.Status < 500 && !contractErr.Retryable
}
