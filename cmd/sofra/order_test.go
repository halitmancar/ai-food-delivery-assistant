package main

import (
	"bytes"
	"encoding/json"
	"io"
	"strings"
	"testing"
	"time"

	"sofra/internal/tools"
	"sofra/internal/ui"
)

type orderInput func([]byte) (int, error)

func (f orderInput) Read(p []byte) (int, error) { return f(p) }

func TestInteractiveOrder(t *testing.T) {
	encoder, err := ui.NewEncoder("../../schema/ui_spec.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 8, 20, 12, 0, 0, 0, time.FixedZone("case", 10800))
	session, err := tools.LoadOrderSession("../../data", "u_ok", func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	step := 0
	token := ""
	input := orderInput(func(p []byte) (int, error) {
		step++
		if step == 1 {
			var proposal struct {
				Blocks []struct {
					ConfirmToken string `json:"confirm_token"`
				}
			}
			if err := json.Unmarshal(output.Bytes(), &proposal); err != nil {
				t.Fatal(err)
			}
			token = proposal.Blocks[0].ConfirmToken
			if token == "" {
				t.Fatal("missing token")
			}
			// Free text is not explicit confirmation in this deterministic CLI.
			return copy(p, "yes and change the items\n"), nil
		}
		if step == 2 || step == 3 {
			return copy(p, "confirm "+token+"\n"), nil
		}
		return 0, io.EOF
	})
	if err := runOrderSession(session, "u_ok", input, &output, encoder); err != nil {
		t.Fatal(err)
	}
	decoder := json.NewDecoder(bytes.NewReader(output.Bytes()))
	for _, decision := range []string{"needs_confirmation", "clarify", "answered", "needs_confirmation"} {
		var response struct {
			Audit  ui.Audit
			Blocks []map[string]any
		}
		if err := decoder.Decode(&response); err != nil {
			t.Fatal(err)
		}
		if response.Audit.Decision != decision {
			t.Fatalf("got %s want %s", response.Audit.Decision, decision)
		}
		if decision == "answered" && (response.Blocks[0]["status"] != "received" || response.Blocks[0]["total_try"] != float64(175)) {
			t.Fatal("wrong committed order")
		}
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		t.Fatal("unexpected response")
	}
}

func TestOrderGateUI(t *testing.T) {
	encoder, err := ui.NewEncoder("../../schema/ui_spec.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, requirement := range []string{"out_of_service_area", "item_unavailable", "age_18_plus", "min_order", "sufficient_funds"} {
		response := orderResultUI("u", tools.OrderResult{Eligibility: tools.OrderEligibility{Requirement: requirement}}, nil)
		if response.Audit.Decision != "blocked" || len(response.Blocks) != 1 {
			t.Fatal("invalid blocked response")
		}
		gate, ok := response.Blocks[0].(ui.VerificationGate)
		if !ok || gate.Requirement != requirement || gate.Reason == "" || gate.CTA == "" {
			t.Fatal("invalid gate")
		}
		var output bytes.Buffer
		if err := encoder.Encode(&output, response); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(output.String(), "confirm_token") {
			t.Fatal("blocked action has token")
		}
	}
}

func TestOrderQuitDoesNotConfirm(t *testing.T) {
	encoder, err := ui.NewEncoder("../../schema/ui_spec.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	session, err := tools.LoadOrderSession("../../data", "u_ok", func() time.Time { return time.Date(2026, 8, 20, 12, 0, 0, 0, time.UTC) })
	if err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	if err := runOrderSession(session, "u_ok", strings.NewReader("quit\n"), &output, encoder); err != nil {
		t.Fatal(err)
	}
	result, err := session.PrepareCart(2)
	if err != nil || result.Confirmation == nil || result.Eligibility.Quote.TotalTRY != 175 {
		t.Fatal("quit changed the cart")
	}
}
