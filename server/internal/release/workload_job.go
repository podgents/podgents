package release

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/podgents/podgents/server/internal/infra"
)

func (w workloadTarget) preDeployJobObjectWithSpec(jobName string, env []any, pullSecretName string) map[string]any {
	container := map[string]any{
		"name":    "pre-deploy",
		"image":   w.Image,
		"command": stringSliceAny(w.Spec.PreDeployCommand),
	}
	if len(env) > 0 {
		container["env"] = env
	}
	if resources := w.resources(); len(resources) > 0 {
		container["resources"] = resources
	}
	podSpec := map[string]any{
		"restartPolicy": "Never",
		"containers":    []any{container},
	}
	if pullSecretName != "" {
		podSpec["imagePullSecrets"] = []any{map[string]any{"name": pullSecretName}}
	}
	labels := anyMap(w.labels())
	labels[releaseLabel] = w.ReleaseID
	labels[componentLabel] = "pre-deploy"
	return map[string]any{
		"apiVersion": "batch/v1",
		"kind":       "Job",
		"metadata": map[string]any{
			"name":      jobName,
			"namespace": w.Namespace,
			"labels":    labels,
		},
		"spec": map[string]any{
			"backoffLimit":            3,
			"ttlSecondsAfterFinished": 3600,
			"template": map[string]any{
				"metadata": map[string]any{"labels": labels},
				"spec":     podSpec,
			},
		},
	}
}

// preDeployJobName derives a per-attempt Job name so retries never reuse a previous run's Job.
func (w workloadTarget) preDeployJobName() string {
	attempt := w.Attempt
	if attempt < 1 {
		attempt = 1
	}
	return "podgents-job-" + shortID(w.ReleaseID) + "-a" + strconv.Itoa(attempt)
}

// runPreDeployJob creates a one-shot batch/v1 Job and waits until it succeeds, fails, or times out.
func runPreDeployJob(ctx context.Context, client *infra.ClusterClient, target workloadTarget,
	env []any, pullSecretName string, timeout, poll time.Duration) (string, error) {
	jobName := target.preDeployJobName()
	jobsPath := "/apis/batch/v1/namespaces/" + target.Namespace + "/jobs"
	jobPath := jobsPath + "/" + jobName

	callCtx, cancel := context.WithTimeout(ctx, client.Timeout())
	_, found, err := getObject(callCtx, client, jobPath)
	cancel()
	if err != nil {
		return jobName, err
	}
	if found {
		if err := deleteJobObject(ctx, client, jobPath); err != nil {
			return jobName, err
		}
	}
	createCtx, createCancel := context.WithTimeout(ctx, client.Timeout())
	status, err := client.Do(createCtx, http.MethodPost, jobsPath, target.preDeployJobObjectWithSpec(jobName, env, pullSecretName), nil)
	createCancel()
	if err != nil {
		return jobName, err
	}
	if status < 200 || status >= 300 {
		return jobName, fmt.Errorf("创建发布前迁移任务返回 HTTP %d", status)
	}

	if timeout <= 0 {
		timeout = 2 * time.Minute
	}
	if poll <= 0 {
		poll = 2 * time.Second
	}
	deadline := time.Now().Add(timeout)
	attempts := ""
	for {
		getCtx, getCancel := context.WithTimeout(ctx, client.Timeout())
		obj, ok, getErr := getObject(getCtx, client, jobPath)
		getCancel()
		if getErr == nil && ok {
			statusMap, _ := obj["status"].(map[string]any)
			if intFromMap(statusMap, "succeeded") >= 1 {
				return jobName, nil
			}
			if message, failed := jobFailedCondition(statusMap); failed {
				if message != "" {
					return jobName, fmt.Errorf("发布前迁移任务 %s 执行失败：%s", jobName, message)
				}
				return jobName, fmt.Errorf("发布前迁移任务 %s 执行失败", jobName)
			}
			if failed := intFromMap(statusMap, "failed"); failed > 0 {
				attempts = fmt.Sprintf("，已失败 %d 次", failed)
			}
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			_ = deleteJobObject(context.WithoutCancel(ctx), client, jobPath)
			return jobName, fmt.Errorf("发布前迁移任务 %s 在等待时间内未完成%s", jobName, attempts)
		}
		select {
		case <-ctx.Done():
			_ = deleteJobObject(context.WithoutCancel(ctx), client, jobPath)
			return jobName, fmt.Errorf("发布前迁移任务 %s 被取消", jobName)
		case <-time.After(poll):
		}
	}
}

func jobFailedCondition(status map[string]any) (string, bool) {
	conditions, _ := status["conditions"].([]any)
	for _, raw := range conditions {
		condition, _ := raw.(map[string]any)
		if fmt.Sprint(condition["type"]) != "Failed" || fmt.Sprint(condition["status"]) != "True" {
			continue
		}
		message, _ := condition["message"].(string)
		return message, true
	}
	return "", false
}

// deleteJobObject removes an existing Job with foreground propagation and waits until it disappears.
func deleteJobObject(ctx context.Context, client *infra.ClusterClient, jobPath string) error {
	delCtx, delCancel := context.WithTimeout(ctx, client.Timeout())
	status, err := client.Do(delCtx, http.MethodDelete, jobPath+"?propagationPolicy=Foreground", nil, nil)
	delCancel()
	if err != nil {
		return err
	}
	if status == http.StatusNotFound {
		return nil
	}
	if status < 200 || status >= 300 {
		return fmt.Errorf("清理上次发布前任务返回 HTTP %d", status)
	}
	deadline := time.Now().Add(30 * time.Second)
	for {
		getCtx, getCancel := context.WithTimeout(ctx, client.Timeout())
		_, exists, getErr := getObject(getCtx, client, jobPath)
		getCancel()
		if getErr != nil {
			return getErr
		}
		if !exists {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("上次发布前任务 %s 未在等待时间内删除", jobPath)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
}
