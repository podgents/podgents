package alerting

import (
	"context"
	"math"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// PreviewRule validates and evaluates a visual or PromQL rule expression against live metrics without persisting it.
func (s *Service) PreviewRule(ctx context.Context, workspaceID string, in RuleInput) RulePreviewResult {
	mode := strings.ToLower(strings.TrimSpace(in.QueryMode))
	if mode == "" {
		mode = QueryModeVisual
	}
	scopeKind := strings.ToLower(strings.TrimSpace(in.ScopeKind))
	if !isValidScopeKind(scopeKind) {
		scopeKind = ScopeMachine
	}
	scopeID := strings.TrimSpace(in.ScopeID)
	if scopeKind == ScopeSystem {
		scopeID = ""
	}
	now := s.now()

	if mode == QueryModeVisual {
		metric := strings.TrimSpace(in.MetricName)
		if metric == "" {
			return RulePreviewResult{Valid: false, Error: "metric_name is required"}
		}
		agg := strings.ToLower(strings.TrimSpace(in.Aggregation))
		if !isValidAggregation(agg) {
			agg = "avg"
		}
		win := in.WindowSeconds
		if win < 15 {
			win = 300
		}
		op := strings.TrimSpace(in.Operator)
		if !isValidOperator(op) {
			op = ">"
		}
		compiled := CompileVisualPromQL(metric, agg, win, in.LabelMatchers, op, in.Threshold)
		samples, err := EvalVisualSeries(ctx, s.store, workspaceID, scopeKind, scopeID, metric, agg, win, in.LabelMatchers, now)
		if err != nil {
			return RulePreviewResult{Valid: false, CompiledPromQL: compiled, Error: err.Error()}
		}
		return buildPreviewResult(compiled, samples, func(smp EvalSample) bool {
			return CompareFloat(smp.Value, op, in.Threshold)
		})
	}

	expr := strings.TrimSpace(in.PromQLExpr)
	if expr == "" {
		return RulePreviewResult{Valid: false, Error: "promql_expr is required"}
	}
	if err := ValidatePromQL(expr); err != nil {
		return RulePreviewResult{Valid: false, CompiledPromQL: expr, Error: err.Error()}
	}
	samples, filtered, err := EvalRuleExpression(ctx, s.store, workspaceID, scopeKind, scopeID, expr, now)
	if err != nil {
		return RulePreviewResult{Valid: false, CompiledPromQL: expr, Error: err.Error()}
	}
	return buildPreviewResult(expr, samples, func(smp EvalSample) bool {
		return filtered || smp.Value != 0
	})
}

func buildPreviewResult(compiled string, samples []EvalSample, isFiring func(EvalSample) bool) RulePreviewResult {
	out := make([]PreviewSeries, 0, len(samples))
	firing := 0
	for _, smp := range samples {
		fire := isFiring(smp)
		if fire {
			firing++
		}
		out = append(out, PreviewSeries{
			TargetKind: smp.TargetKind,
			TargetID:   smp.TargetID,
			Labels:     smp.Labels,
			Value:      roundDisplay(smp.Value),
			Firing:     fire,
		})
	}
	return RulePreviewResult{
		Valid:          true,
		CompiledPromQL: compiled,
		SeriesCount:    len(out),
		FiringCount:    firing,
		Series:         out,
	}
}

func normalizeRuleInput(in RuleInput) (RuleInput, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" || utf8.RuneCountInString(name) > 120 {
		return RuleInput{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "name"})
	}
	desc := truncateRunes(strings.TrimSpace(in.Description), 500)
	scopeKind := strings.ToLower(strings.TrimSpace(in.ScopeKind))
	if !isValidScopeKind(scopeKind) {
		return RuleInput{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "scope_kind"})
	}
	scopeID := strings.TrimSpace(in.ScopeID)
	if scopeKind == ScopeSystem {
		scopeID = ""
	} else if scopeID != "" {
		if _, err := uuid.Parse(scopeID); err != nil {
			return RuleInput{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "scope_id"})
		}
	}
	severity := strings.ToLower(strings.TrimSpace(in.Severity))
	if severity == "" {
		severity = SeverityWarning
	}
	if !isValidSeverity(severity) {
		return RuleInput{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "severity"})
	}
	mode := strings.ToLower(strings.TrimSpace(in.QueryMode))
	if mode == "" {
		mode = QueryModeVisual
	}
	if mode != QueryModeVisual && mode != QueryModePromQL {
		return RuleInput{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "query_mode"})
	}

	metricName := strings.TrimSpace(in.MetricName)
	agg := strings.ToLower(strings.TrimSpace(in.Aggregation))
	if agg == "" {
		agg = "avg"
	}
	if !isValidAggregation(agg) {
		return RuleInput{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "aggregation"})
	}
	win := in.WindowSeconds
	if win == 0 {
		win = 300
	}
	if win < 15 || win > 86400 {
		return RuleInput{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "window_seconds"})
	}
	op := strings.TrimSpace(in.Operator)
	if op == "" {
		op = ">"
	}
	if !isValidOperator(op) {
		return RuleInput{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "operator"})
	}
	if math.IsNaN(in.Threshold) || math.IsInf(in.Threshold, 0) {
		return RuleInput{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "threshold"})
	}
	noData := strings.ToLower(strings.TrimSpace(in.NoDataBehavior))
	if noData == "" {
		noData = NoDataIgnore
	}
	if noData != NoDataIgnore && noData != NoDataAlert {
		return RuleInput{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "no_data_behavior"})
	}
	matchers := sanitizeMatchers(in.LabelMatchers)
	promqlExpr := strings.TrimSpace(in.PromQLExpr)

	if mode == QueryModeVisual {
		if metricName == "" || len(metricName) > 160 {
			return RuleInput{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "metric_name"})
		}
	} else {
		if promqlExpr == "" || len(promqlExpr) > 2000 {
			return RuleInput{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "promql_expr"})
		}
		if err := ValidatePromQL(promqlExpr); err != nil {
			return RuleInput{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "promql_expr", "reason": err.Error()})
		}
		if metricName == "" {
			metricName = ExtractPrimaryMetric(promqlExpr)
		}
	}

	evalInterval := in.EvalIntervalSeconds
	if evalInterval == 0 {
		evalInterval = 30
	}
	if evalInterval < 15 || evalInterval > 3600 {
		return RuleInput{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "eval_interval_seconds"})
	}
	if in.ForSeconds < 0 || in.ForSeconds > 86400 {
		return RuleInput{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "for_seconds"})
	}
	if in.RepeatIntervalSeconds < 0 || in.RepeatIntervalSeconds > 604800 {
		return RuleInput{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "repeat_interval_seconds"})
	}
	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	notifyResolve := true
	if in.NotifyOnResolve != nil {
		notifyResolve = *in.NotifyOnResolve
	}
	labels := trimStringMap(in.Labels)
	anns := trimStringMap(in.Annotations)
	if desc != "" && anns["summary"] == "" {
		anns["summary"] = desc
	}

	return RuleInput{
		Name:                  name,
		Description:           desc,
		ScopeKind:             scopeKind,
		ScopeID:               scopeID,
		PresetID:              strings.TrimSpace(in.PresetID),
		Enabled:               &enabled,
		Severity:              severity,
		QueryMode:             mode,
		MetricName:            metricName,
		Aggregation:           agg,
		WindowSeconds:         win,
		LabelMatchers:         matchers,
		Operator:              op,
		Threshold:             in.Threshold,
		NoDataBehavior:        noData,
		PromQLExpr:            promqlExpr,
		EvalIntervalSeconds:   evalInterval,
		ForSeconds:            in.ForSeconds,
		RepeatIntervalSeconds: in.RepeatIntervalSeconds,
		NotifyOnResolve:       &notifyResolve,
		Labels:                labels,
		Annotations:           anns,
	}, nil
}

func trimStringMap(in map[string]string) map[string]string {
	out := map[string]string{}
	for k, v := range in {
		if tk, tv := strings.TrimSpace(k), strings.TrimSpace(v); tk != "" && tv != "" {
			out[tk] = tv
		}
	}
	return out
}
