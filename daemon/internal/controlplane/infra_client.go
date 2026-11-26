package controlplane

import (
	"context"
	"encoding/json"
)

// This file implements the infrastructure execution protocol: claiming steps and
// reporting progress and results. As with the run scheduling protocol, all
// requests are authenticated with machine credentials; step params may carry
// purpose-injected write-only values such as join tokens, which callers must
// not log or forward.

// InfraStep is an infrastructure step dispatched to an execution machine.
type InfraStep struct {
	StepID         string         `json:"step_id"`
	OperationID    string         `json:"operation_id"`
	Kind           string         `json:"kind"`
	WorkspaceID    string         `json:"workspace_id"`
	ClusterID      string         `json:"cluster_id,omitempty"`
	EnvironmentID  string         `json:"environment_id,omitempty"`
	Name           string         `json:"name"`
	Seq            int            `json:"seq"`
	Attempt        int            `json:"attempt"`
	Params         map[string]any `json:"params"`
	LeaseExpiresAt string         `json:"lease_expires_at"`
}

// InfraStepProgress is a stage progress report; the server extends the lease on receipt.
type InfraStepProgress struct {
	Stage      string         `json:"stage"`
	Message    string         `json:"message"`
	Level      string         `json:"level,omitempty"`
	Attributes map[string]any `json:"attributes,omitempty"`
}

// InfraStepResult is the step's final result. Secrets are write-only: stored encrypted by the server and never echoed back.
type InfraStepResult struct {
	State   string            `json:"state"`
	Detail  string            `json:"detail,omitempty"`
	Error   *InfraStepError   `json:"error,omitempty"`
	Result  map[string]any    `json:"result,omitempty"`
	Secrets map[string]string `json:"secrets,omitempty"`
}

// InfraStepError identifies the failing stage and a stable error code.
type InfraStepError struct {
	Stage   string `json:"stage,omitempty"`
	Code    string `json:"code,omitempty"`
	Message string `json:"message,omitempty"`
}

// ClaimInfraStep claims a pending step; returns nil when no step is available.
func (c *Client) ClaimInfraStep(ctx context.Context) (*InfraStep, error) {
	var response struct {
		Step *InfraStep `json:"step"`
	}
	if err := c.postRun(ctx, "/api/v1/machines/infra-operations/claim", map[string]any{}, &response); err != nil {
		return nil, err
	}
	return response.Step, nil
}

// ReportInfraStepProgress reports stage progress and renews the lease.
func (c *Client) ReportInfraStepProgress(ctx context.Context, stepID string, in InfraStepProgress) error {
	return c.postRun(ctx, "/api/v1/machines/infra-operations/"+stepID+"/progress", in, nil)
}

// ReportInfraStepResult submits the step's final state. Repeating the same final state is idempotent.
func (c *Client) ReportInfraStepResult(ctx context.Context, stepID string, in InfraStepResult) (json.RawMessage, error) {
	var response json.RawMessage
	if err := c.postRun(ctx, "/api/v1/machines/infra-operations/"+stepID+"/result", in, &response); err != nil {
		return nil, err
	}
	return response, nil
}
