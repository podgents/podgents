package sqlkit

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestUpdateBuilder(t *testing.T) {
	b := NewUpdate("agents").
		Set("name", "alpha").
		SetIf("description", false, "ignored").
		SetIf("description", true, "updated").
		SetExpr("version = version + 1").
		SetExpr("tags = array_append(tags, ?)", "prod").
		WhereEq("workspace_id", "ws-1").
		Where("id = ? AND deleted_at IS NULL", "ag-1").
		Returning("id, version")

	if !b.HasSets() {
		t.Fatal("expected HasSets to be true")
	}
	sql, args := b.Build()
	wantSQL := "UPDATE agents SET name = $1, description = $2, version = version + 1, tags = array_append(tags, $3) WHERE workspace_id = $4 AND id = $5 AND deleted_at IS NULL RETURNING id, version"
	if sql != wantSQL {
		t.Fatalf("unexpected sql:\n got: %s\nwant: %s", sql, wantSQL)
	}
	if len(args) != 5 || args[0] != "alpha" || args[1] != "updated" || args[2] != "prod" || args[3] != "ws-1" || args[4] != "ag-1" {
		t.Fatalf("unexpected args: %#v", args)
	}
}

func TestWhereBuilder(t *testing.T) {
	w := NewWhere("ws-1").
		And("workspace_id = $1").
		AndEqNonEmpty("status", "active").
		AndEqNonEmpty("owner_id", "   ").
		AndAny("id", []string{"a", "b"}).
		And("created_at >= ?", 42)

	wantClause := "WHERE workspace_id = $1 AND status = $2 AND id = ANY($3) AND created_at >= $4"
	if got := w.Clause(); got != wantClause {
		t.Fatalf("got %q, want %q", got, wantClause)
	}
	if len(w.Args()) != 4 {
		t.Fatalf("expected 4 args, got %d", len(w.Args()))
	}
}

func TestCursors(t *testing.T) {
	now := time.Date(2026, 12, 18, 8, 40, 1, 123456789, time.UTC)

	c := EncodeTimeIDCursor(now, "topic-123")
	ts, id, err := DecodeTimeIDCursor(c)
	if err != nil {
		t.Fatalf("DecodeTimeIDCursor error: %v", err)
	}
	if !ts.Equal(now) || id != "topic-123" {
		t.Fatalf("got (%v, %q), want (%v, %q)", ts, id, now, "topic-123")
	}

	pc := EncodePinnedTimeIDCursor(true, now, "topic-456")
	pinned, pts, pid, err := DecodePinnedTimeIDCursor(pc)
	if err != nil {
		t.Fatalf("DecodePinnedTimeIDCursor error: %v", err)
	}
	if !pinned || !pts.Equal(now) || pid != "topic-456" {
		t.Fatalf("got (%v, %v, %q)", pinned, pts, pid)
	}

	// Legacy 2-part cursor decodes as unpinned.
	pinned, pts, pid, err = DecodePinnedTimeIDCursor(c)
	if err != nil || pinned || !pts.Equal(now) || pid != "topic-123" {
		t.Fatalf("legacy decode failed: pinned=%v ts=%v id=%q err=%v", pinned, pts, pid, err)
	}

	if _, _, err := DecodeTimeIDCursor("%%%not-base64%%%"); !errors.Is(err, ErrInvalidCursor) {
		t.Fatalf("expected ErrInvalidCursor, got %v", err)
	}
}

func TestPaginationAndErrors(t *testing.T) {
	if got := ClampLimit(0, 20, 100); got != 20 {
		t.Fatalf("got %d, want 20", got)
	}
	if got := ClampLimit(250, 20, 100); got != 100 {
		t.Fatalf("got %d, want 100", got)
	}
	page, more := TrimPage([]int{1, 2, 3}, 2)
	if !more || len(page) != 2 {
		t.Fatalf("unexpected TrimPage: page=%v more=%v", page, more)
	}

	sentinel := errors.New("not found")
	if !errors.Is(MapNotFound(fmt.Errorf("wrap: %w", pgx.ErrNoRows), sentinel), sentinel) {
		t.Fatal("MapNotFound should map wrapped pgx.ErrNoRows")
	}

	uniqErr := fmt.Errorf("insert: %w", &pgconn.PgError{Code: CodeUniqueViolation, ConstraintName: "idx_unique_name"})
	if !IsUniqueViolation(uniqErr) || !IsUniqueViolation(uniqErr, "idx_unique_name") || IsUniqueViolation(uniqErr, "other") {
		t.Fatal("IsUniqueViolation mismatch")
	}
	if got := UniqueNonEmpty([]string{" a ", "", "b", "a", "  "}); len(got) != 2 || got[0] != "a" || got[1] != "b" {
		t.Fatalf("unexpected UniqueNonEmpty: %#v", got)
	}
	if canon, ok := CanonicalUUID(" 8B00B41E95204BA2A002C97A274C591B "); !ok || canon != "8b00b41e-9520-4ba2-a002-c97a274c591b" {
		t.Fatalf("unexpected CanonicalUUID: %q ok=%v", canon, ok)
	}
	if _, ok := CanonicalUUID("not-a-uuid"); ok {
		t.Fatal("expected invalid UUID to fail")
	}
}

type stubBatchResults struct {
	pgx.BatchResults
	err error
}

func (s stubBatchResults) Exec() (pgconn.CommandTag, error) { return pgconn.CommandTag{}, s.err }
func (s stubBatchResults) Close() error                     { return nil }

type stubBatchQuerier struct {
	batchErr  error
	execCalls []string
	failSQL   string
}

func (s *stubBatchQuerier) Query(context.Context, string, ...any) (pgx.Rows, error) { return nil, nil }
func (s *stubBatchQuerier) QueryRow(context.Context, string, ...any) pgx.Row        { return nil }
func (s *stubBatchQuerier) SendBatch(context.Context, *pgx.Batch) pgx.BatchResults {
	return stubBatchResults{err: s.batchErr}
}
func (s *stubBatchQuerier) Exec(_ context.Context, sql string, _ ...any) (pgconn.CommandTag, error) {
	s.execCalls = append(s.execCalls, sql)
	if sql == s.failSQL {
		return pgconn.CommandTag{}, errors.New("row fk error")
	}
	return pgconn.CommandTag{}, nil
}

func TestExecBatchBestEffortFallback(t *testing.T) {
	q := &stubBatchQuerier{batchErr: errors.New("batch failed"), failSQL: "BAD"}
	var b pgx.Batch
	b.Queue("OK1")
	b.Queue("BAD")
	b.Queue("OK2")

	err := ExecBatchBestEffort(context.Background(), q, &b)
	if err == nil || err.Error() != "row fk error" {
		t.Fatalf("expected row fk error, got %v", err)
	}
	if len(q.execCalls) != 3 || q.execCalls[0] != "OK1" || q.execCalls[1] != "BAD" || q.execCalls[2] != "OK2" {
		t.Fatalf("expected all 3 statements replayed independently, got %#v", q.execCalls)
	}
}

func BenchmarkEncodeTimeIDCursor(b *testing.B) {
	ts := time.Date(2026, 12, 18, 8, 40, 1, 123456789, time.UTC)
	b.ReportAllocs()
	for b.Loop() {
		_ = EncodeTimeIDCursor(ts, "8b00b41e-9520-4ba2-a002-c97a274c591b")
	}
}

func BenchmarkDecodePinnedTimeIDCursor(b *testing.B) {
	ts := time.Date(2026, 12, 18, 8, 40, 1, 123456789, time.UTC)
	encoded := EncodePinnedTimeIDCursor(true, ts, "8b00b41e-9520-4ba2-a002-c97a274c591b")
	b.ReportAllocs()
	for b.Loop() {
		_, _, _, err := DecodePinnedTimeIDCursor(encoded)
		if err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkUpdateBuilder(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		_, _ = NewUpdate("agents").
			Set("name", "alpha").
			Set("description", "desc").
			Set("enabled", true).
			SetExpr("updated_at = now()").
			WhereEq("workspace_id", "ws-1").
			WhereEq("id", "ag-1").
			Returning("id, updated_at").
			Build()
	}
}
