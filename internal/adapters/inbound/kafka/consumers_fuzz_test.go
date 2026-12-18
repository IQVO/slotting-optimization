package kafka_test

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	kafkago "github.com/segmentio/kafka-go"

	kafkaconsumer "github.com/claudioed/slotting-optimization/internal/adapters/inbound/kafka"
)

// The consumers run here over the in-memory read models and ledgers, which never fail. With them EVERY outcome of
// HandleMessage is deterministic (not a CloudEvent, a type nobody acts on, a payload that cannot be decoded, values
// the use case refuses), and the consumer contract is that those are logged and returned as nil: a non-nil error
// would make the loop retry a poison message until it is dead-lettered, a panic would kill the process.
// The one documented exception is the relocation consumer (DeadLetterInvalid, ADR 0010): a StockRelocated that can
// never be applied is reported as a poison message so the loop dead-letters it at once.

const (
	typeSlotPlanGenerated = "com.warehouse.wms.slotting-optimization.slotplan.SlotPlanGenerated"
	typeSlotPlanApproved  = "com.warehouse.wms.slotting-optimization.slotplan.SlotPlanApproved"
	typeSlotPlanRejected  = "com.warehouse.wms.slotting-optimization.slotplan.SlotPlanRejected"
)

// fuzzedEventTypes are the CloudEvents types the consumers dispatch on, plus one they must ignore. The fuzzer picks
// one by index so a mutated payload reaches every decode path, not just the "unknown type" early return.
var fuzzedEventTypes = []string{
	kafkaconsumer.TypeSiteSkuDemandChanged,
	kafkaconsumer.TypeProductClassified,
	kafkaconsumer.TypeProductDimensionsDeclared,
	kafkaconsumer.TypeProductMeasured,
	kafkaconsumer.TypeProductPackLevelDeclared,
	kafkaconsumer.TypeProductPackLevelRetired,
	kafkaconsumer.TypeProductPackLevelMeasured,
	kafkaconsumer.TypeZoneRegistered,
	kafkaconsumer.TypeLocationSlotRegistered,
	kafkaconsumer.TypeLocationSlotDecommissioned,
	kafkaconsumer.TypeStockRelocated,
	typeSlotPlanGenerated,
	typeSlotPlanApproved,
	typeSlotPlanRejected,
	"com.warehouse.wms.somebody.else.Unrelated",
}

type fuzzedConsumer struct {
	name   string
	handle func(context.Context, []byte) error
	// poisonOK: the consumer dead-letters what it can never apply (it returns the poison error).
	poisonOK bool
}

// fuzzedSet is one fresh set of consumers over fresh in-memory stores, plus the analytics fakes the oracle reads.
type fuzzedSet struct {
	consumers []fuzzedConsumer
	proj      *fakeProjection
	dlq       *fakeDLQWriter
}

func newFuzzedSet(t *testing.T) *fuzzedSet {
	c := newCopies()
	s := newExecStores()
	s.storePlan9(t)
	proj, dlq := &fakeProjection{}, &fakeDLQWriter{}
	analytics := &kafkaconsumer.AnalyticsConsumer{
		Projection: proj, DLQ: dlq, DLQTopic: "warehouse.slotting-optimization.analytics.dlq", Logger: testLogger(), Retry: fastRetry,
	}
	fromConsumer := func(c *kafkaconsumer.Consumer, poisonOK bool) fuzzedConsumer {
		return fuzzedConsumer{name: c.Name, handle: c.HandleMessage, poisonOK: poisonOK}
	}
	return &fuzzedSet{
		consumers: []fuzzedConsumer{
			fromConsumer(c.demandConsumer(""), false),
			fromConsumer(c.demandConsumer("SITE-1"), false),
			fromConsumer(c.productConsumer(), false),
			fromConsumer(c.packLevelConsumer(), false),
			fromConsumer(c.layoutConsumer(), false),
			fromConsumer(s.consumer(&fakeDLQWriter{}), true),
			{name: "analytics", handle: func(ctx context.Context, b []byte) error {
				return analytics.HandleMessage(ctx, kafkago.Message{Value: b})
			}},
		},
		proj: proj, dlq: dlq,
	}
}

// handleAll hands raw to every consumer and checks the contract; label describes the input for a failure message.
func (s *fuzzedSet) handleAll(t *testing.T, raw []byte, label string) {
	t.Helper()
	for _, c := range s.consumers {
		err := c.handle(context.Background(), raw)
		if err == nil {
			continue
		}
		if c.poisonOK && strings.Contains(err.Error(), "poison message") {
			continue
		}
		t.Fatalf("%s consumer returned %v for a never-failing store (%s)", c.name, err, label)
	}
	// Analytics: a message is projected, dead-lettered byte for byte, or skipped: never two of those.
	dead := s.dlq.published()
	if s.proj.count()+len(dead) > 1 {
		t.Fatalf("analytics projected %d and dead-lettered %d for one message (%s)", s.proj.count(), len(dead), label)
	}
	if len(dead) == 1 && !bytes.Equal(dead[0].Value, raw) {
		t.Fatalf("analytics dead-lettered %q, want the original bytes %q", dead[0].Value, raw)
	}
}

func fuzzCloudEvent(id, typ, subject string, data []byte) []byte {
	env := map[string]any{
		"specversion": "1.0", "id": id, "source": "/fuzz", "type": typ,
		"time": "2026-10-08T14:00:00Z", "datacontenttype": "application/json",
	}
	if subject != "" {
		env["subject"] = subject
	}
	if json.Valid(data) {
		env["data"] = json.RawMessage(data)
	} else {
		env["data"] = string(data)
	}
	b, err := json.Marshal(env)
	if err != nil {
		return nil
	}
	return b
}

// FuzzConsumersHandleEventData: a well-formed CloudEvents 1.0 envelope around ANY data payload never panics a
// consumer and never makes it return an error (the relocation consumer may return its poison marker).
func FuzzConsumersHandleEventData(f *testing.F) {
	seeds := []struct {
		typ  uint8
		data string
	}{
		{0, `{"source_order_id":"o1","line_no":1,"site_id":"SITE-1","sku":"SKU-1","demanded_units":12,"due_at":"2026-10-09T10:00:00Z","state":"ACTIVE","assignment_version":"v1"}`},
		{1, classifiedHazmat}, {2, declared}, {3, measured},
		{4, caseDeclaredData},
		{5, `{"sku":"SKU-1","level":"CASE","gtin":"24006381333935","effective_to":"2026-11-01T00:00:00Z","version":4}`},
		{7, `{"zoneId":"WH1-FWD-AMB","siteCode":"WH1","zoneCode":"FWD","temperatureClass":"Ambient","hazmat":false}`},
		{8, `{"locationCode":"L-1","zoneId":"WH1-FWD-AMB","maxWeightKg":40,"maxVolumeM3":0.5}`},
		{9, `{"locationCode":"L-1"}`},
		{10, relocatedData("rel-1", "SKU-R1", fromA01, toA02, "plan-9:0")},
		{12, `{"plan_id":"plan-9","site_id":"WH1"}`},
		{6, `null`}, {0, `[]`}, {10, `{"quantity":"x"}`}, {12, `{"plan_id":1}`},
	}
	for _, s := range seeds {
		f.Add(s.typ, "ev-1", "plan-9", []byte(s.data))
	}
	f.Fuzz(func(t *testing.T, typeIdx uint8, id, subject string, data []byte) {
		typ := fuzzedEventTypes[int(typeIdx)%len(fuzzedEventTypes)]
		raw := fuzzCloudEvent(id, typ, subject, data)
		if raw == nil {
			t.Skip()
		}
		newFuzzedSet(t).handleAll(t, raw, "type "+typ+", data "+string(data))
	})
}

// FuzzConsumersHandleRawMessage: any bytes at all on a topic never panic a consumer and never make it return an
// error (a non-CloudEvent is logged and skipped).
func FuzzConsumersHandleRawMessage(f *testing.F) {
	f.Add([]byte(`{}`))
	f.Add([]byte(`not json`))
	f.Add([]byte(legacyFlat))
	f.Add([]byte(`{"specversion":"1.0","id":"1","source":"/s","type":"` + kafkaconsumer.TypeStockRelocated + `"}`))
	f.Add([]byte(`{"specversion":"1.0","id":"1","source":"/s","type":"` + typeSlotPlanApproved + `","subject":"plan-1","data":{"plan_id":"other"}}`))
	f.Add([]byte{0x00, 0xff, '{'})
	f.Fuzz(func(t *testing.T, raw []byte) {
		newFuzzedSet(t).handleAll(t, raw, "raw "+string(raw))
	})
}

// TestFuzzSeedsReachTheApplyPaths: the seed corpus is not vacuous. A valid demand line is stored, a valid
// SlotPlanApproved is projected and a valid StockRelocated is recorded against the stored plan.
func TestFuzzSeedsReachTheApplyPaths(t *testing.T) {
	s := newFuzzedSet(t)
	s.handleAll(t, fuzzCloudEvent("ev-1", kafkaconsumer.TypeSiteSkuDemandChanged, "o1/line/1",
		[]byte(`{"source_order_id":"o1","line_no":1,"site_id":"SITE-1","sku":"SKU-1","demanded_units":12,"due_at":"2026-10-09T10:00:00Z","state":"ACTIVE","assignment_version":"v1"}`)), "demand")
	s.handleAll(t, fuzzCloudEvent("ev-2", typeSlotPlanApproved, "plan-9", []byte(`{"plan_id":"plan-9","site_id":"WH1"}`)), "analytics")
	if s.proj.count() != 1 {
		t.Fatalf("a valid SlotPlanApproved was projected %d times, want once", s.proj.count())
	}
	x := newExecStores()
	x.storePlan9(t)
	raw := fuzzCloudEvent("ev-3", kafkaconsumer.TypeStockRelocated, "rel-1", []byte(relocatedData("rel-1", "SKU-R1", fromA01, toA02, "plan-9:0")))
	if err := x.consumer(&fakeDLQWriter{}).HandleMessage(context.Background(), raw); err != nil {
		t.Fatal(err)
	}
	if got := x.executions(t); len(got) != 1 {
		t.Fatalf("executions = %+v, want the relocation recorded", got)
	}
}
