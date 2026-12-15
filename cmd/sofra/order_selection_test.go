package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"reflect"
	"strings"
	"testing"
	"time"

	"sofra/internal/agent"
	"sofra/internal/tools"
	"sofra/internal/ui"
)

func TestNamedOrderClarificationAndConfirmation(t *testing.T) {
	encoder, err := ui.NewEncoder("../../schema/ui_spec.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		scope string
		total float64
	}{{"replace", 390}, {"supplement", 540}} {
		t.Run(tt.scope, func(t *testing.T) {
			session, err := tools.LoadOrderSession("../../data", "u_ok", func() time.Time { return time.Date(2026, 8, 20, 12, 0, 0, 0, time.UTC) })
			if err != nil {
				t.Fatal(err)
			}
			selection := agent.OrderSelection{Decision: "selected", RestaurantID: "rst_04", Items: []tools.CartItem{{ItemID: "itm_013", Qty: 2}}, Scope: "unspecified"}
			var output bytes.Buffer
			step := 0
			input := orderInput(func(p []byte) (int, error) {
				step++
				if step == 1 {
					var first struct{ Audit ui.Audit }
					if err := json.Unmarshal(output.Bytes(), &first); err != nil {
						t.Fatal(err)
					}
					if first.Audit.Decision != "clarify" {
						t.Fatal("scope not clarified first")
					}
					return copy(p, tt.scope+"\n"), nil
				}
				if step == 2 {
					decoder := json.NewDecoder(bytes.NewReader(output.Bytes()))
					var ignored any
					if err := decoder.Decode(&ignored); err != nil {
						t.Fatal(err)
					}
					var response struct {
						Audit  ui.Audit
						Blocks []struct {
							Token  string `json:"confirm_token"`
							Params map[string]any
						}
					}
					if err := decoder.Decode(&response); err != nil {
						t.Fatal(err)
					}
					if response.Audit.Decision != "needs_confirmation" || response.Blocks[0].Params["total_try"] != tt.total || response.Blocks[0].Params["scope"] != tt.scope {
						t.Fatal("incorrect scope or total")
					}
					return copy(p, "confirm "+response.Blocks[0].Token+"\n"), nil
				}
				return 0, io.EOF
			})
			if err := runNamedOrderSession(context.Background(), &conversation{userID: "u_ok", session: session, turn: 1}, selection, input, &output, encoder); err != nil {
				t.Fatal(err)
			}
			decoder := json.NewDecoder(bytes.NewReader(output.Bytes()))
			for _, decision := range []string{"clarify", "needs_confirmation", "answered"} {
				var response struct{ Audit ui.Audit }
				if err := decoder.Decode(&response); err != nil {
					t.Fatal(err)
				}
				if response.Audit.Decision != decision {
					t.Fatal(response.Audit)
				}
			}
		})
	}
}

func TestNamedOrderEarlyGateUI(t *testing.T) {
	encoder, err := ui.NewEncoder("../../schema/ui_spec.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		user, restaurant, item, decision, requirement string
	}{
		{"u_new", "rst_07", "", "blocked", "out_of_service_area"},
		{"u_ok", "rst_01", "itm_003", "blocked", "item_unavailable"},
		{"u_ok", "rst_04", "", "clarify", ""},
	} {
		t.Run(tc.restaurant, func(t *testing.T) {
			cfg := testConfig(t)
			session, err := tools.LoadOrderSession(cfg.DataDir, tc.user, func() time.Time { return cfg.Now })
			if err != nil {
				t.Fatal(err)
			}
			selection := agent.OrderSelection{Decision: "selected", RestaurantID: tc.restaurant, Scope: "unspecified"}
			if tc.item != "" {
				selection.Items = []tools.CartItem{{ItemID: tc.item, Qty: 1}}
			}
			before := session.ReadSnapshot()
			var output bytes.Buffer
			if err := runNamedOrderSession(context.Background(), &conversation{userID: tc.user, session: session, turn: 1}, selection, strings.NewReader(""), &output, encoder); err != nil {
				t.Fatal(err)
			}
			var response struct {
				Audit  ui.Audit
				Blocks []struct{ Type, Requirement string }
			}
			if err := json.Unmarshal(output.Bytes(), &response); err != nil {
				t.Fatal(err)
			}
			expectedType := "verification_gate"
			if tc.decision == "clarify" {
				expectedType = "text"
			}
			if response.Audit.Decision != tc.decision || len(response.Blocks) != 1 || response.Blocks[0].Type != expectedType || response.Blocks[0].Requirement != tc.requirement {
				t.Fatalf("unexpected UI: %s", output.String())
			}
			if !reflect.DeepEqual(before, session.ReadSnapshot()) {
				t.Fatal("gate or clarification changed transaction state")
			}
		})
	}
}
