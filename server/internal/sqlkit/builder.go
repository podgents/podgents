package sqlkit

import (
	"strconv"
	"strings"

	"github.com/google/uuid"
)

// UpdateBuilder constructs parameterized PostgreSQL UPDATE statements with automatic $N argument numbering.
type UpdateBuilder struct {
	table     string
	sets      []string
	wheres    []string
	args      []any
	returning string
}

// NewUpdate starts a dynamic UPDATE builder for table.
func NewUpdate(table string) *UpdateBuilder {
	return &UpdateBuilder{table: table}
}

// Set appends "col = $N" with val.
func (b *UpdateBuilder) Set(col string, val any) *UpdateBuilder {
	b.args = append(b.args, val)
	b.sets = append(b.sets, col+" = $"+strconv.Itoa(len(b.args)))
	return b
}

// SetIf appends "col = $N" only when present is true.
func (b *UpdateBuilder) SetIf(col string, present bool, val any) *UpdateBuilder {
	if present {
		b.Set(col, val)
	}
	return b
}

// SetExpr appends a raw assignment expression (e.g. "updated_at = now()").
// Each '?' placeholder in expr is replaced sequentially with $N bound to args.
func (b *UpdateBuilder) SetExpr(expr string, args ...any) *UpdateBuilder {
	b.sets = append(b.sets, b.bindPlaceholders(expr, args))
	return b
}

// Where appends a WHERE predicate where each '?' placeholder is replaced sequentially with $N bound to args.
func (b *UpdateBuilder) Where(expr string, args ...any) *UpdateBuilder {
	b.wheres = append(b.wheres, b.bindPlaceholders(expr, args))
	return b
}

// WhereEq appends "col = $N" to the WHERE clause.
func (b *UpdateBuilder) WhereEq(col string, val any) *UpdateBuilder {
	b.args = append(b.args, val)
	b.wheres = append(b.wheres, col+" = $"+strconv.Itoa(len(b.args)))
	return b
}

// Returning sets the RETURNING projection columns.
func (b *UpdateBuilder) Returning(cols string) *UpdateBuilder {
	b.returning = strings.TrimSpace(cols)
	return b
}

// HasSets reports whether at least one SET assignment has been added.
func (b *UpdateBuilder) HasSets() bool {
	return len(b.sets) > 0
}

// Build renders the complete UPDATE statement and its bound argument slice.
func (b *UpdateBuilder) Build() (string, []any) {
	var sb strings.Builder
	sb.Grow(64 + len(b.sets)*24 + len(b.wheres)*20 + len(b.returning))
	sb.WriteString("UPDATE ")
	sb.WriteString(b.table)
	sb.WriteString(" SET ")
	for i, s := range b.sets {
		if i > 0 {
			sb.WriteString(", ")
		}
		sb.WriteString(s)
	}
	if len(b.wheres) > 0 {
		sb.WriteString(" WHERE ")
		for i, w := range b.wheres {
			if i > 0 {
				sb.WriteString(" AND ")
			}
			sb.WriteString(w)
		}
	}
	if b.returning != "" {
		sb.WriteString(" RETURNING ")
		sb.WriteString(b.returning)
	}
	return sb.String(), b.args
}

func (b *UpdateBuilder) bindPlaceholders(expr string, args []any) string {
	return bindPlaceholders(expr, &b.args, args)
}

// WhereBuilder builds parameterized WHERE clauses with sequential PostgreSQL $N placeholders.
type WhereBuilder struct {
	conds []string
	args  []any
}

// NewWhere starts an empty WHERE builder with optional initial bound arguments.
func NewWhere(initialArgs ...any) *WhereBuilder {
	args := make([]any, len(initialArgs))
	copy(args, initialArgs)
	return &WhereBuilder{args: args}
}

// And appends a condition where each '?' placeholder is replaced sequentially with $N bound to args.
func (w *WhereBuilder) And(expr string, args ...any) *WhereBuilder {
	w.conds = append(w.conds, bindPlaceholders(expr, &w.args, args))
	return w
}

// AndEq appends "col = $N".
func (w *WhereBuilder) AndEq(col string, val any) *WhereBuilder {
	w.args = append(w.args, val)
	w.conds = append(w.conds, col+" = $"+strconv.Itoa(len(w.args)))
	return w
}

// AndEqNonEmpty appends "col = $N" only when val is non-empty after trimming.
func (w *WhereBuilder) AndEqNonEmpty(col, val string) *WhereBuilder {
	if trimmed := strings.TrimSpace(val); trimmed != "" {
		w.AndEq(col, trimmed)
	}
	return w
}

// AndAny appends "col = ANY($N)" bound to vals (e.g. []string).
func (w *WhereBuilder) AndAny(col string, vals any) *WhereBuilder {
	w.args = append(w.args, vals)
	w.conds = append(w.conds, col+" = ANY($"+strconv.Itoa(len(w.args))+")")
	return w
}

// AddArg appends a raw argument and returns its "$N" placeholder string.
func (w *WhereBuilder) AddArg(val any) string {
	w.args = append(w.args, val)
	return "$" + strconv.Itoa(len(w.args))
}

// Clause returns "WHERE c1 AND c2 ..." or an empty string if no conditions were added.
func (w *WhereBuilder) Clause() string {
	if len(w.conds) == 0 {
		return ""
	}
	return "WHERE " + strings.Join(w.conds, " AND ")
}

// Conds returns the joined condition list without the leading "WHERE ".
func (w *WhereBuilder) Conds() string {
	return strings.Join(w.conds, " AND ")
}

// Args returns the bound argument slice.
func (w *WhereBuilder) Args() []any {
	return w.args
}

// CanonicalUUID parses s and returns its canonical lowercase hyphenated UUID string.
func CanonicalUUID(s string) (string, bool) {
	parsed, err := uuid.Parse(strings.TrimSpace(s))
	if err != nil {
		return "", false
	}
	return parsed.String(), true
}

// UniqueNonEmpty trims and deduplicates strings while preserving first-seen order for batch ANY($1) queries.
func UniqueNonEmpty(values []string) []string {
	if len(values) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(values))
	out := make([]string, 0, len(values))
	for _, value := range values {
		trimmed := strings.TrimSpace(value)
		if trimmed == "" {
			continue
		}
		if _, ok := seen[trimmed]; ok {
			continue
		}
		seen[trimmed] = struct{}{}
		out = append(out, trimmed)
	}
	return out
}

func bindPlaceholders(expr string, target *[]any, args []any) string {
	if len(args) == 0 || !strings.ContainsRune(expr, '?') {
		*target = append(*target, args...)
		return expr
	}
	var sb strings.Builder
	sb.Grow(len(expr) + len(args)*3)
	argIdx := 0
	for i := 0; i < len(expr); i++ {
		if expr[i] == '?' && argIdx < len(args) {
			*target = append(*target, args[argIdx])
			argIdx++
			sb.WriteByte('$')
			sb.WriteString(strconv.Itoa(len(*target)))
			continue
		}
		sb.WriteByte(expr[i])
	}
	if argIdx < len(args) {
		*target = append(*target, args[argIdx:]...)
	}
	return sb.String()
}
