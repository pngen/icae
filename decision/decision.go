// Package decision is the ICAE layer's decision interface: the ops a gate
// may call over the AGIOS wire protocol, and the layer process's main. The
// cost ledger and the pricing models used for replay live in this process.
package decision

import (
	"encoding/json"
	"fmt"

	"icae/agioswire"
	"icae/ledger"
	"icae/models"
	"icae/replay"
)

// Layer is the name announced in the hello and in describe.
const Layer = "icae"

// ExecutionRef is the request body for the ops that name one execution.
type ExecutionRef struct {
	ExecutionID string `json:"execution_id"`
}

// HashRef is the request body for verify_integrity.
type HashRef struct {
	ExpectedHash string `json:"expected_hash"`
}

var ops = []agioswire.Op{
	{Op: "describe", Request: "null", Response: "description"},
	{Op: "add_pricing_model", Request: "models.PricingModel", Response: "null"},
	{Op: "add_event", Request: "models.CostEvent", Response: "string (ledger hash after the event)"},
	{Op: "events", Request: "null", Response: "[]models.CostEvent"},
	{Op: "execution_events", Request: "ExecutionRef", Response: "[]models.CostEvent"},
	{Op: "total_cost", Request: "null", Response: "float64"},
	{Op: "ledger_hash", Request: "null", Response: "string"},
	{Op: "verify_integrity", Request: "HashRef", Response: "bool"},
	{Op: "replay_execution", Request: "ExecutionRef", Response: "float64"},
	{Op: "compare_replay", Request: "ExecutionRef", Response: "replay.ReplayResult"},
}

// State is the layer state the ops act on.
type State struct {
	ledger *ledger.CostLedger
	engine *replay.ReplayEngine
}

// NewState returns an empty ledger and a replay engine with no pricing models.
func NewState() *State {
	return &State{
		ledger: ledger.NewCostLedger(),
		engine: replay.NewReplayEngine(map[string]models.PricingModel{}),
	}
}

// Handle serves one op.
func (s *State) Handle(op string, request json.RawMessage) (any, error) {
	switch op {
	case "describe":
		if err := agioswire.NoRequest(op, request); err != nil {
			return nil, err
		}
		types := agioswire.Schemas(models.PricingModel{}, models.CostEvent{}, ExecutionRef{}, HashRef{}, replay.ReplayResult{})
		return agioswire.Describe(Layer, ops, types), nil
	case "add_pricing_model":
		var model models.PricingModel
		if err := agioswire.Decode(op, request, &model); err != nil {
			return nil, err
		}
		return nil, s.engine.AddPricingModel(model)
	case "add_event":
		var event models.CostEvent
		if err := agioswire.Decode(op, request, &event); err != nil {
			return nil, err
		}
		if err := s.ledger.AddEvent(event); err != nil {
			return nil, err
		}
		return s.ledger.GetLedgerHash(), nil
	case "events":
		if err := agioswire.NoRequest(op, request); err != nil {
			return nil, err
		}
		return s.ledger.GetEvents(), nil
	case "execution_events":
		var ref ExecutionRef
		if err := agioswire.Decode(op, request, &ref); err != nil {
			return nil, err
		}
		return s.ledger.GetEventsByExecution(ref.ExecutionID), nil
	case "total_cost":
		if err := agioswire.NoRequest(op, request); err != nil {
			return nil, err
		}
		return s.ledger.GetTotalCost(), nil
	case "ledger_hash":
		if err := agioswire.NoRequest(op, request); err != nil {
			return nil, err
		}
		return s.ledger.GetLedgerHash(), nil
	case "verify_integrity":
		var ref HashRef
		if err := agioswire.Decode(op, request, &ref); err != nil {
			return nil, err
		}
		return s.ledger.VerifyIntegrityBool(ref.ExpectedHash), nil
	case "replay_execution":
		var ref ExecutionRef
		if err := agioswire.Decode(op, request, &ref); err != nil {
			return nil, err
		}
		return s.engine.ReplayExecution(ref.ExecutionID, s.ledger)
	case "compare_replay":
		var ref ExecutionRef
		if err := agioswire.Decode(op, request, &ref); err != nil {
			return nil, err
		}
		return s.engine.CompareReplayWithOriginal(ref.ExecutionID, s.ledger), nil
	}
	return nil, fmt.Errorf("unknown op `%s`", op)
}

// Rules is what the protocol enforces for this layer: it keeps state
// between calls, so every request must name the epoch it was made for.
var Rules = agioswire.Rules{
	EpochBound: true,
}

// Run is the layer process's main: the startup line, the decision
// interface when AGIOS_GATE_TOKEN is set, then the supervised wait.
func Run() {
	agioswire.RunRules(Layer, Rules, NewState().Handle)
}
