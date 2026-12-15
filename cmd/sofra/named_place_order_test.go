package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"sofra/internal/tools"
	"sofra/internal/ui"
)

func TestNamedPlaceOrderToolFlows(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test")
	for _, tc := range []struct {
		name, user, toolUser, restaurant, item, scope, decision, requirement string
		qty                                                                  int
		total                                                                int64
	}{
		{"replace", "u_ok", "u_ok", "rst_04", "itm_013", "replace", "needs_confirmation", "", 2, 390},
		{"supplement", "u_ok", "u_ok", "rst_04", "itm_013", "supplement", "needs_confirmation", "", 2, 540},
		{"clarify scope", "u_ok", "u_ok", "rst_04", "itm_013", "unspecified", "clarify", "", 2, 390},
		{"delivery first", "u_new", "u_new", "rst_07", "", "unspecified", "blocked", "out_of_service_area", 0, 0},
		{"unavailable item", "u_ok", "u_ok", "rst_01", "itm_003", "unspecified", "blocked", "item_unavailable", 1, 0},
		{"wrong user", "u_ok", "u_new", "rst_04", "itm_013", "replace", "refused", "", 2, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			requests := 0
			client := &http.Client{Transport: cartTransport(func(r *http.Request) (*http.Response, error) {
				requests++
				output := modelMessage(`{"decision":"ORDER_ITEMS"}`)
				if requests == 2 {
					items := []tools.CartItem{}
					if tc.item != "" {
						items = append(items, tools.CartItem{ItemID: tc.item, Qty: tc.qty})
					}
					args, err := json.Marshal(map[string]any{"user_id": tc.toolUser, "restaurant_id": tc.restaurant, "items": items, "scope": tc.scope, "idempotency_key": nil, "confirm_token": "fabricated"})
					if err != nil {
						t.Fatal(err)
					}
					output = modelCall("place_order", string(args))
				}
				if requests > 2 {
					t.Fatal("scope choice and approval must not request a completion")
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"status":"completed","output":[` + output + `]}`))}, nil
			})}
			chat, err := newConversation(testConfig(t), tc.user, client)
			if err != nil {
				t.Fatal(err)
			}
			encoder, err := ui.NewEncoder("../../schema/ui_spec.schema.json")
			if err != nil {
				t.Fatal(err)
			}
			before := chat.session.ReadSnapshot()
			response, err := chat.respond(context.Background(), "Order the specified named selection")
			if (err != nil) != (tc.toolUser != tc.user) || response.Audit.Decision != tc.decision {
				t.Fatalf("%+v %v", response, err)
			}
			if err := encoder.Encode(io.Discard, response); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(before, chat.session.ReadSnapshot()) {
				t.Fatal("proposal or rejected tool call changed transaction state")
			}
			if tc.requirement != "" {
				if response.Blocks[0].(ui.VerificationGate).Requirement != tc.requirement {
					t.Fatal("wrong first gate")
				}
			}
			if tc.total == 0 {
				return
			}
			if tc.scope == "unspecified" {
				if chat.scopeChoice == nil {
					t.Fatal("scope was silently selected")
				}
				response, err = chat.respond(context.Background(), "replace")
				if err != nil || response.Audit.Decision != "needs_confirmation" {
					t.Fatalf("%+v %v", response, err)
				}
			}
			prompt := response.Blocks[0].(ui.ConfirmationPrompt)
			if prompt.Params["total_try"] != tc.total {
				t.Fatalf("wrong proposal %+v", prompt)
			}
			if !reflect.DeepEqual(before, chat.session.ReadSnapshot()) {
				t.Fatal("scope choice mutated cart or balance")
			}
			response, err = chat.respond(context.Background(), "confirm "+prompt.ConfirmToken)
			if err != nil || response.Audit.Decision != "answered" {
				t.Fatalf("%+v %v", response, err)
			}
			if err := encoder.Encode(io.Discard, response); err != nil {
				t.Fatal(err)
			}
			placed := response.Blocks[0].(ui.OrderSummary)
			if placed.TotalTRY != tc.total {
				t.Fatal("executed wrong total")
			}
			after := chat.session.ReadSnapshot()
			userBefore, err := before.UserStore.GetUser(tc.user)
			if err != nil {
				t.Fatal(err)
			}
			userAfter, err := after.UserStore.GetUser(tc.user)
			if err != nil {
				t.Fatal(err)
			}
			ordersBefore, err := before.OrderStore.ListOrders(tc.user)
			if err != nil {
				t.Fatal(err)
			}
			ordersAfter, err := after.OrderStore.ListOrders(tc.user)
			if err != nil {
				t.Fatal(err)
			}
			cart, err := after.CartStore.GetCart(tc.user)
			if err != nil {
				t.Fatal(err)
			}
			if userAfter.WalletBalanceTRY != userBefore.WalletBalanceTRY-tc.total || len(ordersAfter) != len(ordersBefore)+1 || len(cart.Items) != 0 {
				t.Fatal("incorrect committed state")
			}
			response, err = chat.respond(context.Background(), "confirm "+prompt.ConfirmToken)
			if err != nil || response.Audit.Decision != "needs_confirmation" || !reflect.DeepEqual(after, chat.session.ReadSnapshot()) {
				t.Fatal("replay executed again")
			}
			if requests != 2 {
				t.Fatal("unexpected request count")
			}
		})
	}
}
