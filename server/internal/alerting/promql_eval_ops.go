package alerting

import (
	"fmt"
	"slices"
)

func (e *evalContext) evalAgg(n *aggNode) (evalResult, error) {
	inner, err := e.eval(n.expr)
	if err != nil {
		return evalResult{}, err
	}
	if inner.isScalar {
		return inner, nil
	}
	if len(inner.vector) == 0 {
		return evalResult{vector: nil}, nil
	}

	if n.op == "topk" || n.op == "bottomk" {
		kRes, err := e.eval(n.param)
		if err != nil || !kRes.isScalar {
			return evalResult{}, fmt.Errorf("%s parameter must be scalar", n.op)
		}
		k := int(kRes.scalar)
		if k <= 0 {
			return evalResult{vector: nil}, nil
		}
		cp := slices.Clone(inner.vector)
		isTop := n.op == "topk"
		slices.SortFunc(cp, func(a, b EvalSample) int {
			if isTop {
				if a.Value > b.Value {
					return -1
				}
				if a.Value < b.Value {
					return 1
				}
				return 0
			}
			if a.Value < b.Value {
				return -1
			}
			if a.Value > b.Value {
				return 1
			}
			return 0
		})
		if k < len(cp) {
			cp = cp[:k]
		}
		return evalResult{vector: cp}, nil
	}

	return evalResult{vector: aggregateSamples(n, inner.vector, e.scopeKind, e.scopeID)}, nil
}

// aggregateSamples streams samples into grouped buckets without allocating per-bucket value slices.
func aggregateSamples(n *aggNode, samples []EvalSample, scopeKind, scopeID string) []EvalSample {
	type bucket struct {
		labels     map[string]string
		targetKind string
		targetID   string
		metric     string
		acc        float64
		count      int
	}
	groupSet := n.groupSet
	if groupSet == nil && len(n.grouping) > 0 {
		groupSet = make(map[string]struct{}, len(n.grouping))
		for _, g := range n.grouping {
			groupSet[g] = struct{}{}
		}
	}

	buckets := make(map[string]*bucket, len(samples))
	keys := make([]string, 0, len(samples))

	for _, s := range samples {
		gl := projectLabelsWithSet(s.Labels, groupSet, n.without)
		gk := labelSignature(gl)
		b, ok := buckets[gk]
		if !ok {
			b = &bucket{
				labels:     gl,
				targetKind: s.TargetKind,
				targetID:   s.TargetID,
				metric:     s.MetricName,
				acc:        s.Value,
				count:      1,
			}
			buckets[gk] = b
			keys = append(keys, gk)
			continue
		}
		if b.targetID != s.TargetID {
			b.targetID = ""
		}
		b.count++
		switch n.op {
		case "sum", "avg":
			b.acc += s.Value
		case "min":
			if s.Value < b.acc {
				b.acc = s.Value
			}
		case "max":
			if s.Value > b.acc {
				b.acc = s.Value
			}
		}
	}
	slices.Sort(keys)

	out := make([]EvalSample, 0, len(keys))
	for _, gk := range keys {
		b := buckets[gk]
		var val float64
		switch n.op {
		case "count":
			val = float64(b.count)
		case "avg":
			val = b.acc / float64(b.count)
		default:
			val = b.acc
		}
		tk, tid := b.targetKind, b.targetID
		if tid == "" && scopeID != "" {
			tk, tid = scopeKind, scopeID
		}
		out = append(out, EvalSample{
			MetricName: b.metric,
			TargetKind: tk,
			TargetID:   tid,
			Labels:     b.labels,
			Value:      val,
		})
	}
	return out
}

func (e *evalContext) evalBinary(n *binaryNode) (evalResult, error) {
	lhs, err := e.eval(n.lhs)
	if err != nil {
		return evalResult{}, err
	}
	rhs, err := e.eval(n.rhs)
	if err != nil {
		return evalResult{}, err
	}

	if n.op == "and" || n.op == "or" || n.op == "unless" {
		return evalSetOp(n.op, lhs, rhs), nil
	}

	isCmp := isValidOperator(n.op)
	if lhs.isScalar && rhs.isScalar {
		if isCmp {
			if CompareFloat(lhs.scalar, n.op, rhs.scalar) {
				return evalResult{isScalar: true, scalar: lhs.scalar, filtered: true}, nil
			}
			return evalResult{vector: nil, filtered: true}, nil
		}
		v, ok := applyArith(lhs.scalar, n.op, rhs.scalar)
		if !ok {
			return evalResult{isScalar: true, scalar: 0}, nil
		}
		return evalResult{isScalar: true, scalar: v}, nil
	}
	if !lhs.isScalar && rhs.isScalar {
		out := make([]EvalSample, 0, len(lhs.vector))
		for _, s := range lhs.vector {
			if isCmp {
				if CompareFloat(s.Value, n.op, rhs.scalar) {
					s.HasFilter = true
					out = append(out, s)
				}
			} else if v, ok := applyArith(s.Value, n.op, rhs.scalar); ok {
				s.Value = v
				out = append(out, s)
			}
		}
		return evalResult{vector: out, filtered: isCmp || lhs.filtered}, nil
	}
	if lhs.isScalar && !rhs.isScalar {
		out := make([]EvalSample, 0, len(rhs.vector))
		for _, s := range rhs.vector {
			if isCmp {
				if CompareFloat(lhs.scalar, n.op, s.Value) {
					s.HasFilter = true
					out = append(out, s)
				}
			} else if v, ok := applyArith(lhs.scalar, n.op, s.Value); ok {
				s.Value = v
				out = append(out, s)
			}
		}
		return evalResult{vector: out, filtered: isCmp || rhs.filtered}, nil
	}

	rhsByKey := make(map[string]EvalSample, len(rhs.vector))
	for _, s := range rhs.vector {
		rhsByKey[seriesMatchKey(s)] = s
	}
	out := make([]EvalSample, 0, len(lhs.vector))
	for _, ls := range lhs.vector {
		rs, ok := rhsByKey[seriesMatchKey(ls)]
		if !ok {
			continue
		}
		if isCmp {
			if CompareFloat(ls.Value, n.op, rs.Value) {
				ls.HasFilter = true
				out = append(out, ls)
			}
		} else if v, valid := applyArith(ls.Value, n.op, rs.Value); valid {
			ls.Value = v
			out = append(out, ls)
		}
	}
	return evalResult{vector: out, filtered: isCmp || lhs.filtered || rhs.filtered}, nil
}

func evalSetOp(op string, lhs, rhs evalResult) evalResult {
	rhsMap := make(map[string]struct{}, len(rhs.vector))
	for _, s := range rhs.vector {
		rhsMap[seriesMatchKey(s)] = struct{}{}
	}
	var out []EvalSample
	switch op {
	case "and":
		out = make([]EvalSample, 0, min(len(lhs.vector), len(rhs.vector)))
		for _, s := range lhs.vector {
			if _, ok := rhsMap[seriesMatchKey(s)]; ok {
				out = append(out, s)
			}
		}
	case "unless":
		out = make([]EvalSample, 0, len(lhs.vector))
		for _, s := range lhs.vector {
			if _, ok := rhsMap[seriesMatchKey(s)]; !ok {
				out = append(out, s)
			}
		}
	case "or":
		out = make([]EvalSample, 0, len(lhs.vector)+len(rhs.vector))
		seen := make(map[string]struct{}, len(lhs.vector))
		for _, s := range lhs.vector {
			seen[seriesMatchKey(s)] = struct{}{}
			out = append(out, s)
		}
		for _, s := range rhs.vector {
			if _, ok := seen[seriesMatchKey(s)]; !ok {
				out = append(out, s)
			}
		}
	}
	return evalResult{vector: out, filtered: lhs.filtered || rhs.filtered}
}
