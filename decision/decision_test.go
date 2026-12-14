package decision

import (
	"encoding/json"
	"net"
	"strings"
	"testing"

	"icae/agioswire"
)

const testToken = "pilot-token-0123456789abcdefghijkl"

// The pricing model and event from the commented demo in main.go.
const pricingModel = `{"id":"12345678-1234-1234-1234-123456789012","version":"v1.0.0","component":"gpt-4",
	"pricing_type":"token","base_unit":"token","tiers":[{"MinQuantity":0,"MaxQuantity":10000,"UnitCost":0.03},
	{"MinQuantity":10000,"MaxQuantity":-1,"UnitCost":0.02}]}`

func costEvent(id, totalCost string) string {
	return `{"event_id":"` + id + `","timestamp":"2026-11-28T12:00:00Z","execution_id":"exec-1","component":"model",
		"action":"invoke","unit_cost":0.03,"quantity":1500,"total_cost":` + totalCost + `,"currency":"USD",
		"cost_source":"openai","pricing_version":"gpt-4:v1.0.0","base_unit":"token"}`
}

func call(t *testing.T, s *State, op, request string) any {
	t.Helper()
	out, err := s.Handle(op, json.RawMessage(request))
	if err != nil {
		t.Fatalf("%s: %v", op, err)
	}
	return out
}

func TestLedgerAndReplayFollowTheEngine(t *testing.T) {
	s := NewState()
	call(t, s, "add_pricing_model", pricingModel)
	hash := call(t, s, "add_event", costEvent("11111111-1111-1111-1111-111111111111", "45.0")).(string)
	if hash == "" || hash != s.ledger.GetLedgerHash() {
		t.Fatalf("add_event returned %q, ledger hash %q", hash, s.ledger.GetLedgerHash())
	}
	if events := call(t, s, "events", `null`); len(s.ledger.GetEvents()) != 1 || events == nil {
		t.Fatalf("events: %v", events)
	}
	if total := call(t, s, "total_cost", `null`).(float64); total != 45.0 {
		t.Fatalf("total %v", total)
	}
	if cost := call(t, s, "replay_execution", `{"execution_id":"exec-1"}`).(float64); cost != 45.0 {
		t.Fatalf("replay %v", cost)
	}
	result, _ := json.Marshal(call(t, s, "compare_replay", `{"execution_id":"exec-1"}`))
	if !strings.Contains(string(result), `"status":"match"`) {
		t.Fatalf("compare: %s", result)
	}
	if ok := call(t, s, "verify_integrity", `{"expected_hash":"`+hash+`"}`).(bool); !ok {
		t.Fatal("ledger failed its own hash")
	}
	if ok := call(t, s, "verify_integrity", `{"expected_hash":"0000"}`).(bool); ok {
		t.Fatal("ledger accepted a wrong hash")
	}
}

func TestInvalidEventsAndRequestsAreRefused(t *testing.T) {
	s := NewState()
	// 45.0 is the only total consistent with 0.03 * 1500.
	if _, err := s.Handle("add_event", json.RawMessage(costEvent("e1", "46.0"))); err == nil {
		t.Fatal("inconsistent total accepted")
	}
	call(t, s, "add_event", costEvent("e1", "45.0"))
	if _, err := s.Handle("add_event", json.RawMessage(costEvent("e1", "45.0"))); err == nil {
		t.Fatal("duplicate event id accepted")
	}
	// No pricing model is loaded, so replay cannot reproduce the cost.
	if _, err := s.Handle("replay_execution", json.RawMessage(`{"execution_id":"exec-1"}`)); err == nil {
		t.Fatal("replay without a pricing model succeeded")
	}
	if _, err := s.Handle("add_pricing_model", json.RawMessage(`{"id":"","version":"v","component":"c","pricing_type":"t","base_unit":"u","tiers":[]}`)); err == nil {
		t.Fatal("invalid pricing model accepted")
	}
	if _, err := s.Handle("wipe_ledger", json.RawMessage(`null`)); err == nil || !strings.Contains(err.Error(), "unknown op") {
		t.Fatalf("unknown op: %v", err)
	}
	if _, err := s.Handle("verify_integrity", json.RawMessage(`{"expected_hash":"x","force":true}`)); err == nil ||
		!strings.Contains(err.Error(), "unknown field `force`") {
		t.Fatalf("unknown field: %v", err)
	}
	if _, err := s.Handle("events", json.RawMessage(`{}`)); err == nil {
		t.Fatal("events accepted a request body")
	}
}

func TestDescribeListsOpsAndTypes(t *testing.T) {
	out, _ := json.Marshal(call(t, NewState(), "describe", `null`))
	text := string(out)
	for _, want := range []string{`"layer":"icae"`, `"op":"compare_replay"`, "struct models.CostEvent {", "type time.Time = string (RFC 3339)"} {
		if !strings.Contains(text, want) {
			t.Errorf("describe missing %q", want)
		}
	}
}

func TestNetworkRoundTripThroughTheDecisionInterface(t *testing.T) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() { _ = agioswire.ServeOn(ln, Layer, []byte(testToken), "test", NewState().Handle) }()
	addr := ln.Addr().String()
	if _, err := agioswire.Call(addr, Layer, []byte(testToken), "add_pricing_model", json.RawMessage(pricingModel)); err != nil {
		t.Fatal(err)
	}
	event := costEvent("11111111-1111-1111-1111-111111111111", "45.0")
	if _, err := agioswire.Call(addr, Layer, []byte(testToken), "add_event", json.RawMessage(event)); err != nil {
		t.Fatal(err)
	}
	reply, err := agioswire.Call(addr, Layer, []byte(testToken), "replay_execution", json.RawMessage(`{"execution_id":"exec-1"}`))
	if err != nil || string(reply.Result) != "45" {
		t.Fatalf("replay: %s, %v", reply.Result, err)
	}
	if _, err := agioswire.Call(addr, Layer, []byte("wrong-token-wrong-token-wrong-token!"), "total_cost", json.RawMessage(`null`)); err == nil ||
		!strings.Contains(err.Error(), "unauthenticated") {
		t.Fatalf("forged: %v", err)
	}
}
