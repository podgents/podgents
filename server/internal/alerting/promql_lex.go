package alerting

import (
	"fmt"
	"strconv"
	"strings"
	"time"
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
		var sb strings.Builder
		sb.Grow(len(metricName) + len(matchers)*24 + 2)
		sb.WriteString(metricName)
		sb.WriteByte('{')
		written := 0
		for _, m := range matchers {
			k := strings.TrimSpace(m.Key)
			if k == "" || !isValidMatcherOp(m.Op) {
				continue
			}
			if written > 0 {
				sb.WriteString(", ")
			}
			sb.WriteString(k)
			sb.WriteString(m.Op)
			sb.WriteString(strconv.Quote(m.Value))
			written++
		}
		if written > 0 {
			sb.WriteByte('}')
			selector = sb.String()
		}
	}

	win := formatPromQLDuration(windowSeconds)
	var lhs string
	switch aggregation {
	case "last":
		lhs = selector
	case "avg", "max", "min", "sum":
		lhs = aggregation + "_over_time(" + selector + "[" + win + "])"
	case "rate", "increase":
		lhs = aggregation + "(" + selector + "[" + win + "])"
	default:
		lhs = "avg_over_time(" + selector + "[" + win + "])"
	}
	if !isValidOperator(operator) {
		operator = ">"
	}
	return lhs + " " + operator + " " + strconv.FormatFloat(threshold, 'f', -1, 64)
}

func formatPromQLDuration(seconds int) string {
	if seconds <= 0 {
		seconds = 300
	}
	if seconds%3600 == 0 {
		return strconv.Itoa(seconds/3600) + "h"
	}
	if seconds%60 == 0 {
		return strconv.Itoa(seconds/60) + "m"
	}
	return strconv.Itoa(seconds) + "s"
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
	n := len(input)
	toks := make([]token, 0, n/4+4)
	i := 0
	for i < n {
		ch := input[i]
		if ch == ' ' || ch == '\t' || ch == '\n' || ch == '\r' || ch == '\v' || ch == '\f' {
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
			toks = append(toks, token{tokOp, input[i : i+1], start})
			i++
		case '=', '!', '<', '>':
			if i+1 < n && (input[i+1] == '=' || input[i+1] == '~') {
				toks = append(toks, token{tokOp, input[i : i+2], start})
				i += 2
			} else if ch == '!' {
				return nil, fmt.Errorf("unexpected '!' at position %d", start)
			} else {
				toks = append(toks, token{tokOp, input[i : i+1], start})
				i++
			}
		case '"', '\'', '`':
			val, nextIdx, err := lexPromQLString(input, i)
			if err != nil {
				return nil, err
			}
			toks = append(toks, token{tokString, val, start})
			i = nextIdx
		default:
			if (ch >= '0' && ch <= '9') || (ch == '.' && i+1 < n && input[i+1] >= '0' && input[i+1] <= '9') {
				for i < n && ((input[i] >= '0' && input[i] <= '9') || input[i] == '.') {
					i++
				}
				if i < n && (input[i] == 's' || input[i] == 'm' || input[i] == 'h' || input[i] == 'd' || input[i] == 'w') {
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

// lexPromQLString slices unescaped strings directly to avoid allocations and falls back to a builder on escapes.
func lexPromQLString(input string, start int) (string, int, error) {
	quote := input[start]
	n := len(input)
	bodyStart := start + 1
	i := bodyStart
	for i < n {
		c := input[i]
		if c == quote {
			return input[bodyStart:i], i + 1, nil
		}
		if c == '\\' && quote != '`' {
			var sb strings.Builder
			sb.Grow(i - bodyStart + 16)
			sb.WriteString(input[bodyStart:i])
			for i < n {
				c = input[i]
				if c == '\\' && i+1 < n {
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
					return sb.String(), i + 1, nil
				}
				sb.WriteByte(c)
				i++
			}
			return "", 0, fmt.Errorf("unterminated string at position %d", start)
		}
		i++
	}
	return "", 0, fmt.Errorf("unterminated string at position %d", start)
}

func isIdentStart(ch byte) bool {
	return (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || ch == '_' || ch == ':'
}

func isIdentChar(ch byte) bool {
	return isIdentStart(ch) || (ch >= '0' && ch <= '9')
}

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
	groupSet map[string]struct{}
	without  bool
	param    promNode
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
