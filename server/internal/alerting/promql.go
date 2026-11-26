package alerting

import (
	"context"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/podgents/podgents/server/internal/monitoring"
)

// EvalSample represents one instant time-series value returned by PromQL or visual rule evaluation.
type EvalSample struct {
	MetricName string
	TargetKind string
	TargetID   string
	Labels     map[string]string
	Value      float64
	HasFilter  bool // true when produced by a comparison operator (already filtered)
}

// CompileVisualPromQL compiles a visual alert rule configuration into a standard PromQL expression.
func CompileVisualPromQL(metricName, aggregation string, windowSeconds int, matchers []LabelMatcher, operator string, threshold float64) string {
	metricName = strings.TrimSpace(metricName)
	if metricName == "" {
		return ""
	}
	selector := metricName
	if len(matchers) > 0 {
		parts := make([]string, 0, len(matchers))
		for _, m := range matchers {
			k := strings.TrimSpace(m.Key)
			if k == "" || !isValidMatcherOp(m.Op) {
				continue
			}
			parts = append(parts, fmt.Sprintf("%s%s%s", k, m.Op, strconv.Quote(m.Value)))
		}
		if len(parts) > 0 {
			selector = fmt.Sprintf("%s{%s}", metricName, strings.Join(parts, ", "))
		}
	}

	win := formatPromQLDuration(windowSeconds)
	var lhs string
	switch aggregation {
	case "last":
		lhs = selector
	case "avg":
		lhs = fmt.Sprintf("avg_over_time(%s[%s])", selector, win)
	case "max":
		lhs = fmt.Sprintf("max_over_time(%s[%s])", selector, win)
	case "min":
		lhs = fmt.Sprintf("min_over_time(%s[%s])", selector, win)
	case "sum":
		lhs = fmt.Sprintf("sum_over_time(%s[%s])", selector, win)
	case "rate":
		lhs = fmt.Sprintf("rate(%s[%s])", selector, win)
	case "increase":
		lhs = fmt.Sprintf("increase(%s[%s])", selector, win)
	default:
		lhs = fmt.Sprintf("avg_over_time(%s[%s])", selector, win)
	}
	if !isValidOperator(operator) {
		operator = ">"
	}
	return fmt.Sprintf("%s %s %s", lhs, operator, strconv.FormatFloat(threshold, 'f', -1, 64))
}

func formatPromQLDuration(seconds int) string {
	if seconds <= 0 {
		seconds = 300
	}
	if seconds%3600 == 0 {
		return fmt.Sprintf("%dh", seconds/3600)
	}
	if seconds%60 == 0 {
		return fmt.Sprintf("%dm", seconds/60)
	}
	return fmt.Sprintf("%ds", seconds)
}

// ValidatePromQL parses a PromQL expression and returns an error if syntax is invalid.
func ValidatePromQL(expr string) error {
	_, err := parsePromQL(expr)
	return err
}

// ExtractPrimaryMetric returns the first metric name referenced by a PromQL expression for chart drilldown.
func ExtractPrimaryMetric(expr string) string {
	node, err := parsePromQL(expr)
	if err != nil {
		return ""
	}
	return findFirstMetric(node)
}

func findFirstMetric(n promNode) string {
	switch v := n.(type) {
	case *selectorNode:
		return v.metric
	case *rangeSelectorNode:
		return v.metric
	case *callNode:
		for _, a := range v.args {
			if m := findFirstMetric(a); m != "" {
				return m
			}
		}
	case *aggNode:
		return findFirstMetric(v.expr)
	case *binaryNode:
		if m := findFirstMetric(v.lhs); m != "" {
			return m
		}
		return findFirstMetric(v.rhs)
	case *unaryNode:
		return findFirstMetric(v.expr)
	}
	return ""
}

// --- Lexer ---

type tokKind int

const (
	tokEOF tokKind = iota
	tokIdent
	tokNumber
	tokString
	tokDuration
	tokLParen
	tokRParen
	tokLBrace
	tokRBrace
	tokLBracket
	tokRBracket
	tokComma
	tokOp // +, -, *, /, %, ==, !=, <=, >=, <, >, =~, !~, =
)

type token struct {
	kind tokKind
	val  string
	pos  int
}

func lexPromQL(input string) ([]token, error) {
	var toks []token
	i := 0
	n := len(input)
	for i < n {
		ch := input[i]
		if unicode.IsSpace(rune(ch)) {
			i++
			continue
		}
		if ch == '#' {
			for i < n && input[i] != '\n' {
				i++
			}
			continue
		}
		start := i
		switch ch {
		case '(':
			toks = append(toks, token{tokLParen, "(", start})
			i++
		case ')':
			toks = append(toks, token{tokRParen, ")", start})
			i++
		case '{':
			toks = append(toks, token{tokLBrace, "{", start})
			i++
		case '}':
			toks = append(toks, token{tokRBrace, "}", start})
			i++
		case '[':
			toks = append(toks, token{tokLBracket, "[", start})
			i++
		case ']':
			toks = append(toks, token{tokRBracket, "]", start})
			i++
		case ',':
			toks = append(toks, token{tokComma, ",", start})
			i++
		case '+', '-', '*', '/', '%':
			toks = append(toks, token{tokOp, string(ch), start})
			i++
		case '=', '!', '<', '>':
			if i+1 < n && (input[i+1] == '=' || input[i+1] == '~') {
				toks = append(toks, token{tokOp, input[i : i+2], start})
				i += 2
			} else if ch == '!' {
				return nil, fmt.Errorf("unexpected '!' at position %d", start)
			} else {
				toks = append(toks, token{tokOp, string(ch), start})
				i++
			}
		case '"', '\'', '`':
			quote := ch
			i++
			var sb strings.Builder
			closed := false
			for i < n {
				c := input[i]
				if c == '\\' && quote != '`' && i+1 < n {
					i++
					switch input[i] {
					case 'n':
						sb.WriteByte('\n')
					case 't':
						sb.WriteByte('\t')
					case '\\', '"', '\'':
						sb.WriteByte(input[i])
					default:
						sb.WriteByte('\\')
						sb.WriteByte(input[i])
					}
					i++
					continue
				}
				if c == quote {
					closed = true
					i++
					break
				}
				sb.WriteByte(c)
				i++
			}
			if !closed {
				return nil, fmt.Errorf("unterminated string at position %d", start)
			}
			toks = append(toks, token{tokString, sb.String(), start})
		default:
			if (ch >= '0' && ch <= '9') || (ch == '.' && i+1 < n && input[i+1] >= '0' && input[i+1] <= '9') {
				for i < n && ((input[i] >= '0' && input[i] <= '9') || input[i] == '.') {
					i++
				}
				// Duration suffix like 5m, 15s, 1h, 7d
				if i < n && (input[i] == 's' || input[i] == 'm' || input[i] == 'h' || input[i] == 'd' || input[i] == 'w') {
					// Check ms
					if input[i] == 'm' && i+1 < n && input[i+1] == 's' {
						i += 2
					} else {
						i++
					}
					toks = append(toks, token{tokDuration, input[start:i], start})
				} else {
					if i < n && (input[i] == 'e' || input[i] == 'E') {
						i++
						if i < n && (input[i] == '+' || input[i] == '-') {
							i++
						}
						for i < n && input[i] >= '0' && input[i] <= '9' {
							i++
						}
					}
					toks = append(toks, token{tokNumber, input[start:i], start})
				}
			} else if isIdentStart(ch) {
				for i < n && isIdentChar(input[i]) {
					i++
				}
				toks = append(toks, token{tokIdent, input[start:i], start})
			} else {
				return nil, fmt.Errorf("unexpected character %q at position %d", ch, start)
			}
		}
	}
	toks = append(toks, token{tokEOF, "", n})
	return toks, nil
}

func isIdentStart(ch byte) bool {
	return (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || ch == '_' || ch == ':'
}

func isIdentChar(ch byte) bool {
	return isIdentStart(ch) || (ch >= '0' && ch <= '9')
}

// --- AST ---

type promNode interface{ promNode() }

type numberNode struct{ val float64 }
type selectorNode struct {
	metric   string
	matchers []LabelMatcher
}
type rangeSelectorNode struct {
	metric   string
	matchers []LabelMatcher
	window   time.Duration
}
type callNode struct {
	fn   string
	args []promNode
}
type aggNode struct {
	op       string
	grouping []string
	without  bool
	param    promNode // for topk / bottomk
	expr     promNode
}
type unaryNode struct {
	op   string
	expr promNode
}
type binaryNode struct {
	op  string
	lhs promNode
	rhs promNode
}

func (*numberNode) promNode()        {}
func (*selectorNode) promNode()      {}
func (*rangeSelectorNode) promNode() {}
func (*callNode) promNode()          {}
func (*aggNode) promNode()           {}
func (*unaryNode) promNode()         {}
func (*binaryNode) promNode()        {}

// --- Parser ---

type promParser struct {
	toks []token
	pos  int
}

func parsePromQL(expr string) (promNode, error) {
	expr = strings.TrimSpace(expr)
	if expr == "" {
		return nil, fmt.Errorf("promql expression is empty")
	}
	toks, err := lexPromQL(expr)
	if err != nil {
		return nil, err
	}
	p := &promParser{toks: toks}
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
	return &aggNode{op: op, grouping: grouping, without: without, param: param, expr: expr}, nil
}

func (p *promParser) parseCall(fn string) (promNode, error) {
	p.next() // '('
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
				if _, err := regexp.Compile(val); err != nil {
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

func parsePromDuration(raw string) (time.Duration, error) {
	if strings.HasSuffix(raw, "ms") {
		n, err := strconv.ParseInt(strings.TrimSuffix(raw, "ms"), 10, 64)
		if err != nil || n <= 0 {
			return 0, fmt.Errorf("invalid duration %q", raw)
		}
		return time.Duration(n) * time.Millisecond, nil
	}
	unit := raw[len(raw)-1]
	n, err := strconv.ParseInt(raw[:len(raw)-1], 10, 64)
	if err != nil || n <= 0 {
		return 0, fmt.Errorf("invalid duration %q", raw)
	}
	switch unit {
	case 's':
		return time.Duration(n) * time.Second, nil
	case 'm':
		return time.Duration(n) * time.Minute, nil
	case 'h':
		return time.Duration(n) * time.Hour, nil
	case 'd':
		return time.Duration(n) * 24 * time.Hour, nil
	case 'w':
		return time.Duration(n) * 7 * 24 * time.Hour, nil
	default:
		return 0, fmt.Errorf("unsupported duration unit %q", raw)
	}
}

// --- Evaluator ---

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
// It returns all evaluated series (with Firing flag when evaluated against a threshold) or comparison-filtered firing series.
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
		if res.filtered && res.scalar == 0 {
			return nil, true, nil
		}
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
		agg := strings.TrimSuffix(n.fn, "_over_time")
		vec, err := e.fetchRangeAgg(rs.metric, rs.matchers, rs.window, agg)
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
		apply := func(v float64) float64 {
			switch n.fn {
			case "abs":
				return math.Abs(v)
			case "ceil":
				return math.Ceil(v)
			case "floor":
				return math.Floor(v)
			default:
				return math.Round(v)
			}
		}
		if r.isScalar {
			r.scalar = apply(r.scalar)
			return r, nil
		}
		for i := range r.vector {
			r.vector[i].Value = apply(r.vector[i].Value)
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
		for i := range r.vector {
			if n.fn == "clamp_min" && r.vector[i].Value < b.scalar {
				r.vector[i].Value = b.scalar
			}
			if n.fn == "clamp_max" && r.vector[i].Value > b.scalar {
				r.vector[i].Value = b.scalar
			}
		}
		return r, nil

	default:
		return evalResult{}, fmt.Errorf("unsupported PromQL function %q", n.fn)
	}
}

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
		cp := append([]EvalSample(nil), inner.vector...)
		sort.Slice(cp, func(i, j int) bool {
			if n.op == "topk" {
				return cp[i].Value > cp[j].Value
			}
			return cp[i].Value < cp[j].Value
		})
		if k < len(cp) {
			cp = cp[:k]
		}
		return evalResult{vector: cp}, nil
	}

	type bucket struct {
		labels     map[string]string
		targetKind string
		targetID   string
		metric     string
		values     []float64
	}
	buckets := map[string]*bucket{}
	var keys []string

	for _, s := range inner.vector {
		gl := projectLabels(s.Labels, n.grouping, n.without)
		gk := labelSignature(gl)
		b, ok := buckets[gk]
		if !ok {
			b = &bucket{
				labels:     gl,
				targetKind: s.TargetKind,
				targetID:   s.TargetID,
				metric:     s.MetricName,
			}
			buckets[gk] = b
			keys = append(keys, gk)
		} else if b.targetID != s.TargetID {
			b.targetID = ""
		}
		b.values = append(b.values, s.Value)
	}
	sort.Strings(keys)

	out := make([]EvalSample, 0, len(keys))
	for _, gk := range keys {
		b := buckets[gk]
		val := aggregateFloats(n.op, b.values)
		tk := b.targetKind
		tid := b.targetID
		if tid == "" && e.scopeID != "" {
			tk = e.scopeKind
			tid = e.scopeID
		}
		out = append(out, EvalSample{
			MetricName: b.metric,
			TargetKind: tk,
			TargetID:   tid,
			Labels:     b.labels,
			Value:      val,
		})
	}
	return evalResult{vector: out}, nil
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

	// Set operators: and, or, unless
	if n.op == "and" || n.op == "or" || n.op == "unless" {
		rhsMap := map[string]EvalSample{}
		for _, s := range rhs.vector {
			rhsMap[seriesMatchKey(s)] = s
		}
		var out []EvalSample
		switch n.op {
		case "and":
			for _, s := range lhs.vector {
				if _, ok := rhsMap[seriesMatchKey(s)]; ok {
					out = append(out, s)
				}
			}
		case "unless":
			for _, s := range lhs.vector {
				if _, ok := rhsMap[seriesMatchKey(s)]; !ok {
					out = append(out, s)
				}
			}
		case "or":
			seen := map[string]bool{}
			for _, s := range lhs.vector {
				k := seriesMatchKey(s)
				seen[k] = true
				out = append(out, s)
			}
			for _, s := range rhs.vector {
				k := seriesMatchKey(s)
				if !seen[k] {
					out = append(out, s)
				}
			}
		}
		return evalResult{vector: out, filtered: lhs.filtered || rhs.filtered}, nil
	}

	isCmp := isValidOperator(n.op)

	if lhs.isScalar && rhs.isScalar {
		if isCmp {
			if CompareFloat(lhs.scalar, n.op, rhs.scalar) {
				return evalResult{isScalar: true, scalar: lhs.scalar, filtered: true}, nil
			}
			return evalResult{isScalar: true, scalar: 0, filtered: true}, nil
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

	// Vector op Vector matched by series labels/target key.
	rhsByKey := map[string]EvalSample{}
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

func (e *evalContext) fetchInstant(metric string, matchers []LabelMatcher, lookback time.Duration) ([]EvalSample, error) {
	if e.store == nil {
		return nil, nil
	}
	eqLabels := exactMatchersMap(matchers)
	targetKind, targetID := e.queryTargetFilter()
	res, err := e.store.QueryRange(e.ctx, monitoring.QueryRequest{
		WorkspaceID: e.workspaceID,
		MetricName:  metric,
		TargetKind:  targetKind,
		TargetID:    targetID,
		Labels:      eqLabels,
		From:        e.now.Add(-lookback),
		To:          e.now,
		StepSeconds: 15,
		Aggregation: "last",
	})
	if err != nil {
		return nil, err
	}
	out := make([]EvalSample, 0, len(res.Series))
	for _, s := range res.Series {
		if !MatchLabels(s.Labels, matchers) {
			continue
		}
		if len(s.Points) == 0 {
			continue
		}
		val := s.Points[len(s.Points)-1].Value
		out = append(out, EvalSample{
			MetricName: s.MetricName,
			TargetKind: s.TargetKind,
			TargetID:   s.TargetID,
			Labels:     s.Labels,
			Value:      val,
		})
	}
	return out, nil
}

func (e *evalContext) fetchRangeAgg(metric string, matchers []LabelMatcher, window time.Duration, agg string) ([]EvalSample, error) {
	if e.store == nil {
		return nil, nil
	}
	if window < 15*time.Second {
		window = 15 * time.Second
	}
	eqLabels := exactMatchersMap(matchers)
	targetKind, targetID := e.queryTargetFilter()
	step := 15
	if window > 2*time.Hour {
		step = 60
	}
	res, err := e.store.QueryRange(e.ctx, monitoring.QueryRequest{
		WorkspaceID: e.workspaceID,
		MetricName:  metric,
		TargetKind:  targetKind,
		TargetID:    targetID,
		Labels:      eqLabels,
		From:        e.now.Add(-window),
		To:          e.now,
		StepSeconds: step,
		Aggregation: "last",
	})
	if err != nil {
		return nil, err
	}
	out := make([]EvalSample, 0, len(res.Series))
	for _, s := range res.Series {
		if !MatchLabels(s.Labels, matchers) || len(s.Points) == 0 {
			continue
		}
		val, ok := computeRangeAggregation(agg, s.Points)
		if !ok {
			continue
		}
		out = append(out, EvalSample{
			MetricName: s.MetricName,
			TargetKind: s.TargetKind,
			TargetID:   s.TargetID,
			Labels:     s.Labels,
			Value:      val,
		})
	}
	return out, nil
}

func (e *evalContext) queryTargetFilter() (string, string) {
	if e.scopeID != "" {
		return e.scopeKind, e.scopeID
	}
	if e.scopeKind != "" {
		return e.scopeKind, ""
	}
	return "", ""
}

func computeRangeAggregation(agg string, pts []monitoring.QueryPoint) (float64, bool) {
	if len(pts) == 0 {
		return 0, false
	}
	switch agg {
	case "last":
		return pts[len(pts)-1].Value, true
	case "count":
		return float64(len(pts)), true
	case "avg":
		var sum float64
		for _, p := range pts {
			sum += p.Value
		}
		return sum / float64(len(pts)), true
	case "sum":
		var sum float64
		for _, p := range pts {
			sum += p.Value
		}
		return sum, true
	case "min":
		m := pts[0].Value
		for _, p := range pts[1:] {
			if p.Value < m {
				m = p.Value
			}
		}
		return m, true
	case "max":
		m := pts[0].Value
		for _, p := range pts[1:] {
			if p.Value > m {
				m = p.Value
			}
		}
		return m, true
	case "delta":
		if len(pts) < 2 {
			return 0, true
		}
		return pts[len(pts)-1].Value - pts[0].Value, true
	case "increase":
		if len(pts) < 2 {
			return 0, true
		}
		var total float64
		for i := 1; i < len(pts); i++ {
			diff := pts[i].Value - pts[i-1].Value
			if diff >= 0 {
				total += diff
			} else {
				// Counter reset: accumulate post-reset value.
				total += pts[i].Value
			}
		}
		return total, true
	case "rate":
		if len(pts) < 2 {
			return 0, true
		}
		dt := float64(pts[len(pts)-1].Timestamp-pts[0].Timestamp) / 1000.0
		if dt <= 0 {
			return 0, true
		}
		inc, _ := computeRangeAggregation("increase", pts)
		return inc / dt, true
	case "irate":
		if len(pts) < 2 {
			return 0, true
		}
		prev, last := pts[len(pts)-2], pts[len(pts)-1]
		dt := float64(last.Timestamp-prev.Timestamp) / 1000.0
		if dt <= 0 {
			return 0, true
		}
		diff := last.Value - prev.Value
		if diff < 0 {
			diff = last.Value
		}
		return diff / dt, true
	default:
		return pts[len(pts)-1].Value, true
	}
}

// CompareFloat evaluates a comparison operator against two floats.
func CompareFloat(lhs float64, op string, rhs float64) bool {
	if math.IsNaN(lhs) || math.IsNaN(rhs) {
		return false
	}
	switch op {
	case ">":
		return lhs > rhs
	case ">=":
		return lhs >= rhs
	case "<":
		return lhs < rhs
	case "<=":
		return lhs <= rhs
	case "==":
		return math.Abs(lhs-rhs) < 1e-9
	case "!=":
		return math.Abs(lhs-rhs) >= 1e-9
	default:
		return false
	}
}

func applyArith(lhs float64, op string, rhs float64) (float64, bool) {
	switch op {
	case "+":
		return lhs + rhs, true
	case "-":
		return lhs - rhs, true
	case "*":
		return lhs * rhs, true
	case "/":
		if rhs == 0 {
			return 0, false
		}
		return lhs / rhs, true
	case "%":
		if rhs == 0 {
			return 0, false
		}
		return math.Mod(lhs, rhs), true
	default:
		return 0, false
	}
}

func aggregateFloats(op string, vals []float64) float64 {
	if len(vals) == 0 {
		return 0
	}
	switch op {
	case "count":
		return float64(len(vals))
	case "sum":
		var s float64
		for _, v := range vals {
			s += v
		}
		return s
	case "avg":
		var s float64
		for _, v := range vals {
			s += v
		}
		return s / float64(len(vals))
	case "min":
		m := vals[0]
		for _, v := range vals[1:] {
			if v < m {
				m = v
			}
		}
		return m
	case "max":
		m := vals[0]
		for _, v := range vals[1:] {
			if v > m {
				m = v
			}
		}
		return m
	default:
		return vals[0]
	}
}

var matchRegexCache sync.Map

func compileAnchoredRegex(pattern string) (*regexp.Regexp, error) {
	if cached, ok := matchRegexCache.Load(pattern); ok {
		return cached.(*regexp.Regexp), nil
	}
	re, err := regexp.Compile("^(?:" + pattern + ")$")
	if err != nil {
		return nil, err
	}
	matchRegexCache.Store(pattern, re)
	return re, nil
}

// MatchLabels reports whether a label set satisfies all provided label matchers.
func MatchLabels(labels map[string]string, matchers []LabelMatcher) bool {
	for _, m := range matchers {
		v := ""
		if labels != nil {
			v = labels[m.Key]
		}
		switch m.Op {
		case "=":
			if v != m.Value {
				return false
			}
		case "!=":
			if v == m.Value {
				return false
			}
		case "=~":
			re, err := compileAnchoredRegex(m.Value)
			if err != nil || !re.MatchString(v) {
				return false
			}
		case "!~":
			re, err := compileAnchoredRegex(m.Value)
			if err != nil || re.MatchString(v) {
				return false
			}
		}
	}
	return true
}

func exactMatchersMap(matchers []LabelMatcher) map[string]string {
	out := map[string]string{}
	for _, m := range matchers {
		if m.Op == "=" && strings.TrimSpace(m.Key) != "" {
			out[strings.TrimSpace(m.Key)] = m.Value
		}
	}
	return out
}

func projectLabels(labels map[string]string, grouping []string, without bool) map[string]string {
	out := map[string]string{}
	if len(grouping) == 0 {
		if without {
			for k, v := range labels {
				out[k] = v
			}
		}
		return out
	}
	set := map[string]bool{}
	for _, g := range grouping {
		set[g] = true
	}
	for k, v := range labels {
		if without {
			if !set[k] {
				out[k] = v
			}
		} else if set[k] {
			out[k] = v
		}
	}
	return out
}

func labelSignature(labels map[string]string) string {
	if len(labels) == 0 {
		return ""
	}
	keys := make([]string, 0, len(labels))
	for k := range labels {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for i, k := range keys {
		if i > 0 {
			b.WriteByte('\x00')
		}
		b.WriteString(k)
		b.WriteByte('=')
		b.WriteString(labels[k])
	}
	return b.String()
}

func seriesMatchKey(s EvalSample) string {
	return s.TargetKind + "\x01" + s.TargetID + "\x01" + labelSignature(s.Labels)
}
