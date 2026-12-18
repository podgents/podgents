package alerting

import (
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"
)

const promqlASTCacheMaxEntries = 512

var (
	promqlASTCacheMu sync.RWMutex
	promqlASTCache   = make(map[string]promNode, 64)
)

type promParser struct {
	toks []token
	pos  int
}

// parsePromQL returns a cached immutable AST for expr, compiling and caching valid expressions on first sight.
func parsePromQL(expr string) (promNode, error) {
	expr = strings.TrimSpace(expr)
	if expr == "" {
		return nil, fmt.Errorf("promql expression is empty")
	}
	promqlASTCacheMu.RLock()
	cached, ok := promqlASTCache[expr]
	promqlASTCacheMu.RUnlock()
	if ok {
		return cached, nil
	}

	node, err := parsePromQLUncached(expr)
	if err != nil {
		return nil, err
	}

	promqlASTCacheMu.Lock()
	if len(promqlASTCache) >= promqlASTCacheMaxEntries {
		clear(promqlASTCache)
	}
	promqlASTCache[expr] = node
	promqlASTCacheMu.Unlock()
	return node, nil
}

func parsePromQLUncached(expr string) (promNode, error) {
	expr = strings.TrimSpace(expr)
	if expr == "" {
		return nil, fmt.Errorf("promql expression is empty")
	}
	toks, err := lexPromQL(expr)
	if err != nil {
		return nil, err
	}
	p := promParser{toks: toks}
	node, err := p.parseOr()
	if err != nil {
		return nil, err
	}
	if p.cur().kind != tokEOF {
		return nil, fmt.Errorf("unexpected token %q at position %d", p.cur().val, p.cur().pos)
	}
	return node, nil
}

func (p *promParser) cur() token { return p.toks[p.pos] }

func (p *promParser) next() token {
	t := p.toks[p.pos]
	if p.pos < len(p.toks)-1 {
		p.pos++
	}
	return t
}

func (p *promParser) parseOr() (promNode, error) {
	lhs, err := p.parseAndUnless()
	if err != nil {
		return nil, err
	}
	for p.cur().kind == tokIdent && strings.EqualFold(p.cur().val, "or") {
		p.next()
		rhs, err := p.parseAndUnless()
		if err != nil {
			return nil, err
		}
		lhs = &binaryNode{op: "or", lhs: lhs, rhs: rhs}
	}
	return lhs, nil
}

func (p *promParser) parseAndUnless() (promNode, error) {
	lhs, err := p.parseComparison()
	if err != nil {
		return nil, err
	}
	for p.cur().kind == tokIdent && (strings.EqualFold(p.cur().val, "and") || strings.EqualFold(p.cur().val, "unless")) {
		op := strings.ToLower(p.next().val)
		rhs, err := p.parseComparison()
		if err != nil {
			return nil, err
		}
		lhs = &binaryNode{op: op, lhs: lhs, rhs: rhs}
	}
	return lhs, nil
}

func (p *promParser) parseComparison() (promNode, error) {
	lhs, err := p.parseAddSub()
	if err != nil {
		return nil, err
	}
	for p.cur().kind == tokOp && isValidOperator(p.cur().val) {
		op := p.next().val
		rhs, err := p.parseAddSub()
		if err != nil {
			return nil, err
		}
		lhs = &binaryNode{op: op, lhs: lhs, rhs: rhs}
	}
	return lhs, nil
}

func (p *promParser) parseAddSub() (promNode, error) {
	lhs, err := p.parseMulDiv()
	if err != nil {
		return nil, err
	}
	for p.cur().kind == tokOp && (p.cur().val == "+" || p.cur().val == "-") {
		op := p.next().val
		rhs, err := p.parseMulDiv()
		if err != nil {
			return nil, err
		}
		lhs = &binaryNode{op: op, lhs: lhs, rhs: rhs}
	}
	return lhs, nil
}

func (p *promParser) parseMulDiv() (promNode, error) {
	lhs, err := p.parseUnary()
	if err != nil {
		return nil, err
	}
	for p.cur().kind == tokOp && (p.cur().val == "*" || p.cur().val == "/" || p.cur().val == "%") {
		op := p.next().val
		rhs, err := p.parseUnary()
		if err != nil {
			return nil, err
		}
		lhs = &binaryNode{op: op, lhs: lhs, rhs: rhs}
	}
	return lhs, nil
}

func (p *promParser) parseUnary() (promNode, error) {
	if p.cur().kind == tokOp && (p.cur().val == "-" || p.cur().val == "+") {
		op := p.next().val
		expr, err := p.parseUnary()
		if err != nil {
			return nil, err
		}
		return &unaryNode{op: op, expr: expr}, nil
	}
	return p.parsePrimary()
}

var aggKeywords = map[string]bool{
	"sum": true, "avg": true, "min": true, "max": true, "count": true, "topk": true, "bottomk": true,
}

func (p *promParser) parsePrimary() (promNode, error) {
	t := p.cur()
	switch t.kind {
	case tokNumber:
		p.next()
		v, err := strconv.ParseFloat(t.val, 64)
		if err != nil {
			return nil, fmt.Errorf("invalid number %q: %w", t.val, err)
		}
		return &numberNode{val: v}, nil

	case tokLParen:
		p.next()
		inner, err := p.parseOr()
		if err != nil {
			return nil, err
		}
		if p.cur().kind != tokRParen {
			return nil, fmt.Errorf("expected ')' at position %d", p.cur().pos)
		}
		p.next()
		return inner, nil

	case tokIdent:
		lower := strings.ToLower(t.val)
		if aggKeywords[lower] && p.isAggAhead() {
			return p.parseAgg()
		}
		p.next()
		if p.cur().kind == tokLParen {
			return p.parseCall(lower)
		}
		return p.parseSelector(t.val)

	default:
		return nil, fmt.Errorf("unexpected token %q at position %d", t.val, t.pos)
	}
}

func (p *promParser) isAggAhead() bool {
	if p.pos+1 >= len(p.toks) {
		return false
	}
	next := p.toks[p.pos+1]
	if next.kind == tokLParen {
		return true
	}
	return next.kind == tokIdent && (strings.EqualFold(next.val, "by") || strings.EqualFold(next.val, "without"))
}

func (p *promParser) parseAgg() (promNode, error) {
	op := strings.ToLower(p.next().val)
	var grouping []string
	without := false

	parseGrouping := func() error {
		if p.cur().kind == tokIdent && (strings.EqualFold(p.cur().val, "by") || strings.EqualFold(p.cur().val, "without")) {
			without = strings.EqualFold(p.next().val, "without")
			if p.cur().kind != tokLParen {
				return fmt.Errorf("expected '(' after by/without at position %d", p.cur().pos)
			}
			p.next()
			for p.cur().kind != tokRParen && p.cur().kind != tokEOF {
				if p.cur().kind != tokIdent {
					return fmt.Errorf("expected label name in grouping at position %d", p.cur().pos)
				}
				grouping = append(grouping, p.next().val)
				if p.cur().kind == tokComma {
					p.next()
				}
			}
			if p.cur().kind != tokRParen {
				return fmt.Errorf("expected ')' in grouping at position %d", p.cur().pos)
			}
			p.next()
		}
		return nil
	}

	if err := parseGrouping(); err != nil {
		return nil, err
	}
	if p.cur().kind != tokLParen {
		return nil, fmt.Errorf("expected '(' after aggregator %q at position %d", op, p.cur().pos)
	}
	p.next()

	var param promNode
	if op == "topk" || op == "bottomk" {
		var err error
		param, err = p.parseOr()
		if err != nil {
			return nil, err
		}
		if p.cur().kind != tokComma {
			return nil, fmt.Errorf("expected ',' after %s parameter at position %d", op, p.cur().pos)
		}
		p.next()
	}
	expr, err := p.parseOr()
	if err != nil {
		return nil, err
	}
	if p.cur().kind != tokRParen {
		return nil, fmt.Errorf("expected ')' after aggregator expression at position %d", p.cur().pos)
	}
	p.next()

	if len(grouping) == 0 {
		if err := parseGrouping(); err != nil {
			return nil, err
		}
	}
	var groupSet map[string]struct{}
	if len(grouping) > 0 {
		groupSet = make(map[string]struct{}, len(grouping))
		for _, g := range grouping {
			groupSet[g] = struct{}{}
		}
	}
	return &aggNode{op: op, grouping: grouping, groupSet: groupSet, without: without, param: param, expr: expr}, nil
}

func (p *promParser) parseCall(fn string) (promNode, error) {
	p.next()
	var args []promNode
	if p.cur().kind != tokRParen {
		for {
			arg, err := p.parseOr()
			if err != nil {
				return nil, err
			}
			args = append(args, arg)
			if p.cur().kind == tokComma {
				p.next()
				continue
			}
			break
		}
	}
	if p.cur().kind != tokRParen {
		return nil, fmt.Errorf("expected ')' in call %s at position %d", fn, p.cur().pos)
	}
	p.next()
	return &callNode{fn: fn, args: args}, nil
}

func (p *promParser) parseSelector(metric string) (promNode, error) {
	var matchers []LabelMatcher
	if p.cur().kind == tokLBrace {
		p.next()
		for p.cur().kind != tokRBrace && p.cur().kind != tokEOF {
			if p.cur().kind != tokIdent {
				return nil, fmt.Errorf("expected label key at position %d", p.cur().pos)
			}
			key := p.next().val
			if p.cur().kind != tokOp || !isValidMatcherOp(p.cur().val) {
				return nil, fmt.Errorf("expected matcher operator at position %d", p.cur().pos)
			}
			op := p.next().val
			if p.cur().kind != tokString {
				return nil, fmt.Errorf("expected quoted label value at position %d", p.cur().pos)
			}
			val := p.next().val
			if op == "=~" || op == "!~" {
				if _, err := compileAnchoredRegex(val); err != nil {
					return nil, fmt.Errorf("invalid regex %q for label %q: %w", val, key, err)
				}
			}
			matchers = append(matchers, LabelMatcher{Key: key, Op: op, Value: val})
			if p.cur().kind == tokComma {
				p.next()
			}
		}
		if p.cur().kind != tokRBrace {
			return nil, fmt.Errorf("expected '}' at position %d", p.cur().pos)
		}
		p.next()
	}

	if p.cur().kind == tokLBracket {
		p.next()
		if p.cur().kind != tokDuration {
			return nil, fmt.Errorf("expected duration inside '[...]' at position %d", p.cur().pos)
		}
		durStr := p.next().val
		dur, err := parsePromDuration(durStr)
		if err != nil {
			return nil, err
		}
		if p.cur().kind != tokRBracket {
			return nil, fmt.Errorf("expected ']' at position %d", p.cur().pos)
		}
		p.next()
		return &rangeSelectorNode{metric: metric, matchers: matchers, window: dur}, nil
	}

	return &selectorNode{metric: metric, matchers: matchers}, nil
}

var promDurationUnits = map[byte]time.Duration{'s': time.Second, 'm': time.Minute, 'h': time.Hour, 'd': 24 * time.Hour, 'w': 7 * 24 * time.Hour}

func parsePromDuration(raw string) (time.Duration, error) {
	if strings.HasSuffix(raw, "ms") {
		n, err := strconv.ParseInt(strings.TrimSuffix(raw, "ms"), 10, 64)
		if err != nil || n <= 0 {
			return 0, fmt.Errorf("invalid duration %q", raw)
		}
		return time.Duration(n) * time.Millisecond, nil
	}
	n, err := strconv.ParseInt(raw[:len(raw)-1], 10, 64)
	if err != nil || n <= 0 {
		return 0, fmt.Errorf("invalid duration %q", raw)
	}
	unit, ok := promDurationUnits[raw[len(raw)-1]]
	if !ok {
		return 0, fmt.Errorf("unsupported duration unit %q", raw)
	}
	return time.Duration(n) * unit, nil
}
