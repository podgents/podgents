package alerting

import (
	"context"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/podgents/podgents/server/internal/monitoring"
)

type evalContext struct {
	ctx         context.Context
	store       *monitoring.PGStore
	workspaceID string
	scopeKind   string
	scopeID     string
	now         time.Time
}

type evalResult struct {
	isScalar bool
	scalar   float64
	vector   []EvalSample
	filtered bool
}

// EvalRuleExpression evaluates either a visual rule or a PromQL rule at timestamp now.
func EvalRuleExpression(
	ctx context.Context,
	store *monitoring.PGStore,
	workspaceID string,
	scopeKind string,
	scopeID string,
	expr string,
	now time.Time,
) ([]EvalSample, bool, error) {
	node, err := parsePromQL(expr)
	if err != nil {
		return nil, false, err
	}
	ec := &evalContext{
		ctx:         ctx,
		store:       store,
		workspaceID: workspaceID,
		scopeKind:   scopeKind,
		scopeID:     scopeID,
		now:         now,
	}
	res, err := ec.eval(node)
	if err != nil {
		return nil, false, err
	}
	if res.isScalar {
		return []EvalSample{{
			TargetKind: scopeKind,
			TargetID:   scopeID,
			Labels:     map[string]string{},
			Value:      res.scalar,
			HasFilter:  res.filtered,
		}}, res.filtered, nil
	}
	return res.vector, res.filtered, nil
}

// EvalVisualSeries evaluates a visual rule's metric query without threshold filtering so callers can inspect all series values.
func EvalVisualSeries(
	ctx context.Context,
	store *monitoring.PGStore,
	workspaceID string,
	scopeKind string,
	scopeID string,
	metricName string,
	aggregation string,
	windowSeconds int,
	matchers []LabelMatcher,
	now time.Time,
) ([]EvalSample, error) {
	if windowSeconds <= 0 {
		windowSeconds = 300
	}
	ec := &evalContext{
		ctx:         ctx,
		store:       store,
		workspaceID: workspaceID,
		scopeKind:   scopeKind,
		scopeID:     scopeID,
		now:         now,
	}
	win := time.Duration(windowSeconds) * time.Second
	if aggregation == "last" {
		return ec.fetchInstant(metricName, matchers, win)
	}
	return ec.fetchRangeAgg(metricName, matchers, win, aggregation)
}

func (e *evalContext) eval(node promNode) (evalResult, error) {
	switch n := node.(type) {
	case *numberNode:
		return evalResult{isScalar: true, scalar: n.val}, nil
	case *selectorNode:
		vec, err := e.fetchInstant(n.metric, n.matchers, 5*time.Minute)
		if err != nil {
			return evalResult{}, err
		}
		return evalResult{vector: vec}, nil
	case *rangeSelectorNode:
		return evalResult{}, fmt.Errorf("range vector %s[...] must be wrapped in a range function", n.metric)
	case *unaryNode:
		r, err := e.eval(n.expr)
		if err != nil {
			return evalResult{}, err
		}
		if n.op == "+" {
			return r, nil
		}
		if r.isScalar {
			r.scalar = -r.scalar
			return r, nil
		}
		for i := range r.vector {
			r.vector[i].Value = -r.vector[i].Value
		}
		return r, nil
	case *callNode:
		return e.evalCall(n)
	case *aggNode:
		return e.evalAgg(n)
	case *binaryNode:
		return e.evalBinary(n)
	default:
		return evalResult{}, fmt.Errorf("unsupported expression node")
	}
}

func (e *evalContext) evalCall(n *callNode) (evalResult, error) {
	switch n.fn {
	case "rate", "irate", "increase", "delta", "avg_over_time", "max_over_time", "min_over_time", "sum_over_time", "count_over_time":
		if len(n.args) != 1 {
			return evalResult{}, fmt.Errorf("%s() requires 1 range vector argument", n.fn)
		}
		rs, ok := n.args[0].(*rangeSelectorNode)
		if !ok {
			return evalResult{}, fmt.Errorf("%s() argument must be a range selector metric[window]", n.fn)
		}
		vec, err := e.fetchRangeAgg(rs.metric, rs.matchers, rs.window, strings.TrimSuffix(n.fn, "_over_time"))
		if err != nil {
			return evalResult{}, err
		}
		return evalResult{vector: vec}, nil

	case "absent":
		if len(n.args) != 1 {
			return evalResult{}, fmt.Errorf("absent() requires 1 vector argument")
		}
		r, err := e.eval(n.args[0])
		if err != nil {
			return evalResult{}, err
		}
		if len(r.vector) == 0 {
			lbls := map[string]string{}
			if sel, ok := n.args[0].(*selectorNode); ok {
				for _, m := range sel.matchers {
					if m.Op == "=" {
						lbls[m.Key] = m.Value
					}
				}
			}
			return evalResult{vector: []EvalSample{{
				TargetKind: e.scopeKind,
				TargetID:   e.scopeID,
				Labels:     lbls,
				Value:      1,
			}}}, nil
		}
		return evalResult{vector: nil}, nil

	case "abs", "ceil", "floor", "round":
		if len(n.args) != 1 {
			return evalResult{}, fmt.Errorf("%s() requires 1 argument", n.fn)
		}
		r, err := e.eval(n.args[0])
		if err != nil {
			return evalResult{}, err
		}
		var fn func(float64) float64
		switch n.fn {
		case "abs":
			fn = math.Abs
		case "ceil":
			fn = math.Ceil
		case "floor":
			fn = math.Floor
		default:
			fn = math.Round
		}
		if r.isScalar {
			r.scalar = fn(r.scalar)
			return r, nil
		}
		for i := range r.vector {
			r.vector[i].Value = fn(r.vector[i].Value)
		}
		return r, nil

	case "clamp_min", "clamp_max":
		if len(n.args) != 2 {
			return evalResult{}, fmt.Errorf("%s() requires 2 arguments", n.fn)
		}
		r, err := e.eval(n.args[0])
		if err != nil {
			return evalResult{}, err
		}
		b, err := e.eval(n.args[1])
		if err != nil || !b.isScalar {
			return evalResult{}, fmt.Errorf("%s() second argument must be scalar", n.fn)
		}
		isMin := n.fn == "clamp_min"
		for i := range r.vector {
			if isMin && r.vector[i].Value < b.scalar {
				r.vector[i].Value = b.scalar
			} else if !isMin && r.vector[i].Value > b.scalar {
				r.vector[i].Value = b.scalar
			}
		}
		return r, nil

	default:
		return evalResult{}, fmt.Errorf("unsupported PromQL function %q", n.fn)
	}
}
