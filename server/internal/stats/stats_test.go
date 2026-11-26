package stats

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// TestTokensAreNormalizedWithoutDoubleCountingCache verifies that 1000 input (600 cached) plus 200 output totals 1200, with cache included rather than added again.
func TestTokensAreNormalizedWithoutDoubleCounting(t *testing.T) {
	input := 1000.0
	output := 200.0
	cacheRead := 600.0
	tokens := tokensFromAggregates(1, 1, &input, &output, &cacheRead, nil, 0, 0)
	if tokens.Completeness != CompletenessComplete {
		t.Fatalf("completeness = %q, want complete", tokens.Completeness)
	}
	if tokens.Total.Value != 1200 {
		t.Fatalf("total = %v, want 1200 (cache must not be added twice)", tokens.Total.Value)
	}
	if tokens.InputIncludingCache.Value != 1000 {
		t.Fatalf("input = %v, want 1000", tokens.InputIncludingCache.Value)
	}
	if tokens.CacheRead.Value != 600 {
		t.Fatalf("cache read = %v, want 600", tokens.CacheRead.Value)
	}
}

// TestTokensMissingIsNotZero verifies that unreported usage is missing, not zero.
func TestTokensMissingIsNotZero(t *testing.T) {
	tokens := tokensFromAggregates(3, 0, nil, nil, nil, nil, 0, 0)
	if tokens.Completeness != CompletenessMissing {
		t.Fatalf("completeness = %q, want missing", tokens.Completeness)
	}
	if !tokens.Total.Missing || tokens.Total.Reason != ReasonNoUsage {
		t.Fatalf("total must be missing with %q, got %+v", ReasonNoUsage, tokens.Total)
	}
	encoded, err := json.Marshal(tokens)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(encoded), `"total":null`) {
		t.Fatalf("missing total must marshal as null, got %s", encoded)
	}
}

// TestTokensZeroAttemptsAreRealZero verifies that zero attempts produce a real zero.
func TestTokensZeroAttemptsAreRealZero(t *testing.T) {
	tokens := tokensFromAggregates(0, 0, nil, nil, nil, nil, 0, 0)
	if tokens.Completeness != CompletenessComplete {
		t.Fatalf("completeness = %q, want complete", tokens.Completeness)
	}
	if tokens.Total.Missing || tokens.Total.Value != 0 {
		t.Fatalf("total = %+v, want real 0", tokens.Total)
	}
}

// TestTokensPartialWhenSomeAttemptsLackUsage verifies that partial usage is marked incomplete and unknown fields are not zero.
func TestTokensPartialWhenSomeAttemptsLackUsage(t *testing.T) {
	input := 500.0
	output := 50.0
	tokens := tokensFromAggregates(2, 1, &input, &output, nil, nil, 0, 0)
	if tokens.Completeness != CompletenessPartial {
		t.Fatalf("completeness = %q, want partial", tokens.Completeness)
	}
	if tokens.InputIncludingCache.Missing {
		t.Fatal("input must still be reported as a lower bound, not dropped")
	}
	if tokens.Attempts != 2 || tokens.UsageSamples != 1 {
		t.Fatalf("attempts/usage samples = %d/%d, want 2/1", tokens.Attempts, tokens.UsageSamples)
	}
	fieldMissing := tokensFromAggregates(1, 1, nil, &output, nil, nil, 1, 0)
	if fieldMissing.Completeness != CompletenessPartial {
		t.Fatalf("missing input field => partial, got %q", fieldMissing.Completeness)
	}
	if len(fieldMissing.MissingFields) != 1 || fieldMissing.MissingFields[0] != "input_tokens" {
		t.Fatalf("missing fields = %v, want [input_tokens]", fieldMissing.MissingFields)
	}
}

// TestSuccessRateZeroDenominatorIsNull verifies that an empty denominator differs from a real 0%.
func TestSuccessRateZeroDenominatorIsNull(t *testing.T) {
	missing := successRate(0, 0)
	if !missing.Missing || missing.Reason != ReasonZeroBase {
		t.Fatalf("zero denominator = %+v, want missing zero_denominator", missing)
	}
	zero := successRate(0, 4)
	if zero.Missing || zero.Value != 0 {
		t.Fatalf("real 0%% = %+v, want value 0", zero)
	}
}

// TestNormalizeUsageKeepsRawFields verifies that normalization does not fill missing raw usage with zero.
func TestNormalizeUsageKeepsRawFields(t *testing.T) {
	if _, ok := normalizeUsage(nil); ok {
		t.Fatal("nil usage must not count as reported")
	}
	partial, ok := normalizeUsage(map[string]any{
		"input_tokens": float64(10), "completeness": CompletenessPartial,
	})
	if !ok {
		t.Fatal("partial usage still counts as reported")
	}
	if partial.Output != nil {
		t.Fatal("missing output must stay nil, not 0")
	}
	if partial.InputIncludingCache == nil || *partial.InputIncludingCache != 10 {
		t.Fatalf("input = %v, want 10", partial.InputIncludingCache)
	}
}

// TestResolveLanguagePrecedence verifies the order: explicit, supported environment, then English.
func TestResolveLanguagePrecedence(t *testing.T) {
	if got := ResolveLanguage("zh-CN", "en-US,en;q=0.9"); got != "zh-CN" {
		t.Fatalf("explicit must win, got %q", got)
	}
	if got := ResolveLanguage("", "fr-FR,en;q=0.8"); got != "en" {
		t.Fatalf("unsupported first entry must fall through to en, got %q", got)
	}
	if got := ResolveLanguage("fr", "zh-CN"); got != "en" {
		t.Fatalf("invalid explicit must fall back to en (not the header), got %q", got)
	}
	if got := ResolveLanguage("", ""); got != "en" {
		t.Fatalf("empty must fall back to en, got %q", got)
	}
	if got := ResolveLanguage("zh_CN", ""); got != "zh-CN" {
		t.Fatalf("zh_CN alias = %q, want zh-CN", got)
	}
}

// TestLabelsFallBackAndRecord verifies that missing translations fall back to English, are recorded, and are not shown as raw keys.
func TestLabelsFallBackAndRecord(t *testing.T) {
	labels := NewLabels("zh-CN")
	if RunStateLabel(labels, "failed") != "失败" {
		t.Fatalf("zh label = %q", RunStateLabel(labels, "failed"))
	}
	if cancelled := RunStateLabel(labels, "cancelled"); cancelled != "已取消" {
		t.Fatalf("cancelled label = %q", cancelled)
	}
	if released := ReleaseStateLabel(labels, "partial"); released != "部分成功" {
		t.Fatalf("partial label = %q", released)
	}
	if missing := labels.Label("no.such.key"); missing != "" {
		t.Fatalf("unknown key must not be shown raw, got %q", missing)
	}
	if len(labels.MissingKeys()) != 1 {
		t.Fatalf("missing keys = %v, want one recorded", labels.MissingKeys())
	}

	fallback := NewLabels("fr")
	if got := RunStateLabel(fallback, "succeeded"); got != "Succeeded" {
		t.Fatalf("unsupported language must render english, got %q", got)
	}
	if len(fallback.MissingKeys()) == 0 {
		t.Fatal("fallback must be recorded")
	}
	if fallback.Language() != FallbackLanguage {
		t.Fatalf("language = %q, want %q", fallback.Language(), FallbackLanguage)
	}
}

// TestBucketKeysFollowDisplayTimezone verifies that New York's 25-hour DST day on 2026-11-01 keeps both repeated 01:30 samples in the same bucket.
func TestBucketKeysFollowDisplayTimezone(t *testing.T) {
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatalf("load location: %v", err)
	}
	from := time.Date(2026, 11, 1, 0, 0, 0, 0, loc).UTC()
	to := from.Add(50 * time.Hour)
	keys := BucketDay.bucketKeys(from, to, loc)
	if len(keys) != 3 {
		t.Fatalf("buckets = %d, want 3 (11-01, 11-02, 11-03)", len(keys))
	}
	if keys[0].Format("2006-01-02") != "2026-11-01" {
		t.Fatalf("first bucket = %s", keys[0].Format("2006-01-02"))
	}
	firstSpan := keys[1].Sub(keys[0])
	if firstSpan != 25*time.Hour {
		t.Fatalf("DST day span = %v, want 25h", firstSpan)
	}
	// Both repeated local 01:30 times fall in the same calendar bucket.
	first := time.Date(2026, 11, 1, 1, 30, 0, 0, time.FixedZone("EDT", -4*3600))
	second := time.Date(2026, 11, 1, 1, 30, 0, 0, time.FixedZone("EST", -5*3600))
	for _, at := range []time.Time{first, second} {
		if at.Before(keys[0]) || !at.Before(keys[1]) {
			t.Fatalf("%v must fall inside the 2026-11-01 bucket", at)
		}
	}
	if keys[0].Equal(keys[1]) {
		t.Fatal("bucket starts must be distinct absolute instants")
	}
}

// TestBucketUnitLabelsAndParsing verifies hour buckets and rejects invalid granularity.
func TestBucketUnitLabelsAndParsing(t *testing.T) {
	if _, err := ParseBucketUnit("minute"); err == nil {
		t.Fatal("unsupported bucket must be rejected")
	}
	unit, err := ParseBucketUnit("hour")
	if err != nil {
		t.Fatal(err)
	}
	keys := unit.bucketKeys(time.Date(2026, 3, 8, 0, 30, 0, 0, time.UTC),
		time.Date(2026, 3, 8, 3, 0, 0, 0, time.UTC), time.UTC)
	if len(keys) != 3 {
		t.Fatalf("hour buckets = %d, want 3", len(keys))
	}
	if keys[0].Format(unit.parseLayout()) != "2026-03-08T00:00" {
		t.Fatalf("hour label = %q", keys[0].Format(unit.parseLayout()))
	}
}

// TestCursorRoundTripAndRejection verifies drill-down pagination cursors.
func TestCursorRoundTripAndRejection(t *testing.T) {
	at := time.Date(2026, 11, 3, 10, 45, 0, 123000000, time.UTC)
	cursor := formatCursor(at, "7c6f0d1e-0000-4000-8000-000000000000")
	parsedAt, parsedID, err := parseCursor(cursor)
	if err != nil {
		t.Fatal(err)
	}
	if !parsedAt.Equal(at) || parsedID != "7c6f0d1e-0000-4000-8000-000000000000" {
		t.Fatalf("cursor round trip = %v %q", parsedAt, parsedID)
	}
	if _, _, err := parseCursor("not-a-cursor"); err == nil {
		t.Fatal("garbage cursor must be rejected")
	} else {
		var apiErr v1.APIError
		if !asAPIError(err, &apiErr) || apiErr.Code != v1.ErrInvalidArgument {
			t.Fatalf("cursor error = %v, want invalid_argument", err)
		}
	}
}

// TestValidateWindow verifies that absolute windows are ordered and no longer than one year.
func TestValidateWindow(t *testing.T) {
	base := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	cases := []struct {
		name   string
		from   time.Time
		to     time.Time
		expect v1.ErrorCode
	}{
		{name: "ok", from: base, to: base.Add(7 * 24 * time.Hour)},
		{name: "reversed", from: base, to: base.Add(-time.Hour), expect: v1.ErrInvalidArgument},
		{name: "equal", from: base, to: base, expect: v1.ErrInvalidArgument},
		{name: "too large", from: base, to: base.Add(400 * 24 * time.Hour), expect: v1.ErrInvalidArgument},
	}
	for _, testCase := range cases {
		err := validateWindow(Filter{From: testCase.from, To: testCase.to})
		if testCase.expect == "" {
			if err != nil {
				t.Fatalf("%s: unexpected error %v", testCase.name, err)
			}
			continue
		}
		var apiErr v1.APIError
		if err == nil || !asAPIError(err, &apiErr) || apiErr.Code != testCase.expect {
			t.Fatalf("%s: error = %v, want %q", testCase.name, err, testCase.expect)
		}
	}
	if err := validateWindow(Filter{}); err == nil {
		t.Fatal("missing window must be rejected")
	}
}

// TestNullableNumberMarshalsWithoutTrailingZero verifies that 1284 serializes as 1284, not 1284.0.
func TestNullableNumberMarshalsWithoutTrailingZero(t *testing.T) {
	encoded, err := json.Marshal(NewNumber(1284))
	if err != nil {
		t.Fatal(err)
	}
	if string(encoded) != "1284" {
		t.Fatalf("encoded = %s, want 1284", encoded)
	}
	decimal, err := json.Marshal(NewNumber(4.62))
	if err != nil {
		t.Fatal(err)
	}
	if string(decimal) != "4.62" {
		t.Fatalf("encoded = %s, want 4.62", decimal)
	}
}

// TestParseDimensionAndDataset verifies parsing of dimensions and export datasets.
func TestParseDimensionAndDataset(t *testing.T) {
	for _, dimension := range []string{"agent", "tool", "project", "app", "environment"} {
		if _, err := ParseBreakdownDimension(dimension); err != nil {
			t.Fatalf("dimension %q: %v", dimension, err)
		}
	}
	if _, err := ParseBreakdownDimension("topic"); err == nil {
		t.Fatal("unsupported dimension must be rejected")
	}
	for _, dataset := range []string{"runs", "releases", "timeseries", "breakdown"} {
		if _, err := ParseExportDataset(dataset); err != nil {
			t.Fatalf("dataset %q: %v", dataset, err)
		}
	}
	if _, err := ParseExportDataset("everything"); err == nil {
		t.Fatal("unsupported dataset must be rejected")
	}
	if !IsKnownTool("") || !IsKnownTool("codex") {
		t.Fatal("empty or known tool must be accepted")
	}
	if !IsKnownTool("cursor") || !IsKnownTool("qoder") {
		t.Fatal("newly supported tools must be accepted")
	}
	if IsKnownTool("unknown-tool") {
		t.Fatal("unknown tool must be rejected")
	}
}

// asAPIError extracts a contract error without importing errors.As in tests.
func asAPIError(err error, target *v1.APIError) bool {
	typed, ok := err.(v1.APIError)
	if !ok {
		return false
	}
	*target = typed
	return true
}

// TestAggregateResourceSamplesKeepsMissingDistinct distinguishes present, partial, stale, no-sample, read-failure, and never-sampled states; missing values are never zero.
func TestAggregateResourceSamplesKeepsMissingDistinct(t *testing.T) {
	now := time.Date(2026, 11, 4, 10, 0, 0, 0, time.UTC)
	ttl := time.Minute
	targetA := SampleTarget{AppID: "app-a", EnvironmentID: "env", ClusterID: "c1"}
	targetB := SampleTarget{AppID: "app-b", EnvironmentID: "env", ClusterID: "c1"}
	value := func(cpu, memory int64, observed time.Time) storedSample {
		return storedSample{ObservedAt: observed, CPUMillicores: &cpu, MemoryBytes: &memory, Pods: 1}
	}

	cases := []struct {
		name         string
		targets      []SampleTarget
		samples      map[string]storedSample
		wantCPU      *int64
		wantMemory   *int64
		wantReason   string
		wantStale    bool
		wantComplete string
		wantSampled  int
	}{{
		name:    "all targets fresh",
		targets: []SampleTarget{targetA, targetB},
		samples: map[string]storedSample{
			targetA.key(): value(750, 1<<30, now.Add(-10*time.Second)),
			targetB.key(): value(250, 1<<29, now.Add(-20*time.Second)),
		},
		wantCPU: ptrInt64(1000), wantMemory: ptrInt64(1<<30 + 1<<29),
		wantComplete: "complete", wantSampled: 2,
	}, {
		name:    "one target has no sample",
		targets: []SampleTarget{targetA, targetB},
		samples: map[string]storedSample{targetA.key(): value(750, 1<<30, now)},
		wantCPU: ptrInt64(750), wantMemory: ptrInt64(1 << 30),
		wantReason: ReasonPartialSample, wantComplete: "partial", wantSampled: 1,
	}, {
		name:    "only stale samples are marked stale",
		targets: []SampleTarget{targetA},
		samples: map[string]storedSample{targetA.key(): value(500, 1<<28, now.Add(-time.Hour))},
		wantCPU: ptrInt64(500), wantMemory: ptrInt64(1 << 28),
		wantReason: ReasonStale, wantStale: true, wantComplete: "partial", wantSampled: 0,
	}, {
		name:       "read failure is not zero",
		targets:    []SampleTarget{targetA},
		samples:    map[string]storedSample{targetA.key(): {ObservedAt: now, Reason: ReasonMetricsUnavailable}},
		wantReason: ReasonMetricsUnavailable, wantComplete: "missing",
	}, {
		name:       "metrics ok but no pod samples",
		targets:    []SampleTarget{targetA},
		samples:    map[string]storedSample{targetA.key(): {ObservedAt: now, Reason: ReasonNoSamples}},
		wantReason: ReasonNoSamples, wantComplete: "missing",
	}, {
		name:       "never sampled",
		targets:    []SampleTarget{targetA},
		samples:    map[string]storedSample{},
		wantReason: ReasonNotSampled, wantComplete: "missing",
	}, {
		name:       "no deployment targets",
		targets:    nil,
		samples:    map[string]storedSample{},
		wantReason: ReasonNotSampled, wantComplete: "complete",
	}}
	for _, item := range cases {
		t.Run(item.name, func(t *testing.T) {
			aggregate := aggregateResourceSamples(item.targets, item.samples, now, ttl)
			if !sameInt64(aggregate.CPUMillicores, item.wantCPU) {
				t.Fatalf("cpu = %v, want %v", aggregate.CPUMillicores, item.wantCPU)
			}
			if !sameInt64(aggregate.MemoryBytes, item.wantMemory) {
				t.Fatalf("memory = %v, want %v", aggregate.MemoryBytes, item.wantMemory)
			}
			if aggregate.Reason != item.wantReason {
				t.Fatalf("reason = %q, want %q", aggregate.Reason, item.wantReason)
			}
			if aggregate.Stale != item.wantStale {
				t.Fatalf("stale = %v, want %v", aggregate.Stale, item.wantStale)
			}
			if aggregate.Completeness != item.wantComplete {
				t.Fatalf("completeness = %q, want %q", aggregate.Completeness, item.wantComplete)
			}
			if aggregate.TargetsSampled != item.wantSampled {
				t.Fatalf("sampled targets = %d, want %d", aggregate.TargetsSampled, item.wantSampled)
			}
			if aggregate.CPUMillicores == nil && item.wantReason == "" {
				t.Fatal("missing cpu must carry a reason")
			}
		})
	}
}

// TestResourceSamplePartsMarshalAsUnits verifies CPU and memory units and missing-value serialization: values are numbers, missing values are null, and units are always explicit.
func TestResourceSamplePartsMarshalAsUnits(t *testing.T) {
	resources := Resources{CPUUnit: "cores", MemoryUnit: "bytes",
		CPUCoresUsed: NewNumber(1.25), MemoryBytes: MissingNumber(ReasonNotSampled)}
	payload, err := json.Marshal(resources)
	if err != nil {
		t.Fatalf("marshal resources: %v", err)
	}
	body := string(payload)
	if !strings.Contains(body, `"cpu_cores_used":1.25`) {
		t.Fatalf("cpu must serialize as a number: %s", body)
	}
	if !strings.Contains(body, `"memory_bytes_used":null`) {
		t.Fatalf("missing memory must serialize as null: %s", body)
	}
	if !strings.Contains(body, `"cpu_unit":"cores"`) || !strings.Contains(body, `"memory_unit":"bytes"`) {
		t.Fatalf("units must be explicit: %s", body)
	}
}

func ptrInt64(value int64) *int64 { return &value }

func sameInt64(got, want *int64) bool {
	if got == nil || want == nil {
		return got == nil && want == nil
	}
	return *got == *want
}
