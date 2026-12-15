package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"sofra/internal/agent"
	"sofra/internal/tools"
	"sofra/internal/ui"
)

func TestOrderConfirmationFollowups(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test")
	for _, scope := range []string{"replace", "supplement"} {
		t.Run(scope, func(t *testing.T) {
			calls := 0
			client := &http.Client{Transport: cartTransport(func(r *http.Request) (*http.Response, error) {
				calls++
				var payload struct{ Input []struct{ Content string } }
				if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
					t.Fatal(err)
				}
				var input struct {
					Question string
					Previous agent.OrderSelection `json:"previous_selection"`
				}
				if len(payload.Input) != 1 {
					t.Fatal("missing edit context")
				}
				if err := json.Unmarshal([]byte(payload.Input[0].Content), &input); err != nil {
					t.Fatal(err)
				}
				if input.Question != "confirm, but make it 5 cheeseburgers" || input.Previous.RestaurantID != "rst_04" || input.Previous.Scope != scope || len(input.Previous.Items) != 1 || input.Previous.Items[0].Qty != 2 {
					t.Fatalf("wrong edit context: %+v", input)
				}
				output := modelCall("place_order", `{"user_id":"u_ok","restaurant_id":"rst_04","items":[{"item_id":"itm_013","qty":5}],"scope":"`+scope+`","idempotency_key":null,"confirm_token":null}`)
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"status":"completed","output":[` + output + `]}`))}, nil
			})}
			exerciseOrderFollowups(t, client, scope)
			if calls != 1 {
				t.Fatalf("edit needed %d model requests, want 1", calls)
			}
		})
	}
}

func TestLiveOrderConfirmationFollowups(t *testing.T) {
	if os.Getenv("SOFRA_LIVE_CONFIRMATION") != "1" {
		t.Skip("set SOFRA_LIVE_CONFIRMATION=1 for focused paid confirmation checks")
	}
	exerciseOrderFollowups(t, &http.Client{Timeout: 60 * time.Second}, "replace")
}

func TestOrderConfirmationAmbiguousEditRevokesApproval(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test")
	client := &http.Client{Transport: cartTransport(func(r *http.Request) (*http.Response, error) {
		output := modelMessage(`{"decision":"clarify"}`)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"status":"completed","output":[` + output + `]}`))}, nil
	})}
	chat, err := newConversation(testConfig(t), "u_ok", client)
	if err != nil {
		t.Fatal(err)
	}
	chat.turn = 1
	proposal := chat.prepareSelection(agent.OrderSelection{Decision: "selected", RestaurantID: "rst_04", Items: []tools.CartItem{{ItemID: "itm_013", Qty: 2}}, Scope: "replace"}, "replace").Blocks[0].(ui.ConfirmationPrompt)
	before := chat.session.ReadSnapshot()
	response, err := chat.respond(context.Background(), "confirm, but change the items somehow")
	if err != nil || response.Audit.Decision != "clarify" {
		t.Fatalf("ambiguous edit: %+v %v", response, err)
	}
	response, err = chat.respond(context.Background(), "confirm "+proposal.ConfirmToken)
	if err != nil || response.Audit.Decision != "refused" {
		t.Fatal("unclear confirmation was not refused")
	}
	// Bypass the CLI to prove the code was revoked in the trusted layer too.
	result, err := chat.session.ConfirmCart(proposal.ConfirmToken, chat.turn+1)
	if err != nil || result.Order != nil || result.Confirmation == nil || result.Confirmation.Token == proposal.ConfirmToken {
		t.Fatal("old approval survived edit")
	}
	if !reflect.DeepEqual(before, chat.session.ReadSnapshot()) {
		t.Fatal("ambiguous edit or stale code changed state")
	}
}

func exerciseOrderFollowups(t *testing.T, client *http.Client, scope string) {
	t.Helper()
	chat, err := newConversation(testConfig(t), "u_ok", client)
	if err != nil {
		t.Fatal(err)
	}
	encoder, err := ui.NewEncoder("../../schema/ui_spec.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	ask := func(q, decision string) ui.Response {
		t.Helper()
		response, err := chat.respond(context.Background(), q)
		if err != nil || response.Audit.Decision != decision {
			t.Fatalf("%s: %+v %v", q, response, err)
		}
		if err := encoder.Encode(io.Discard, response); err != nil {
			t.Fatal(err)
		}
		return response
	}
	chat.turn = 1
	initial := chat.prepareSelection(agent.OrderSelection{Decision: "selected", RestaurantID: "rst_04", Items: []tools.CartItem{{ItemID: "itm_013", Qty: 2}}, Scope: scope}, scope).Blocks[0].(ui.ConfirmationPrompt)
	before := chat.session.ReadSnapshot()
	edited := ask("confirm, but make it 5 cheeseburgers", "needs_confirmation").Blocks[0].(ui.ConfirmationPrompt)
	expected := int64(975)
	if scope == "supplement" {
		expected += 150
	}
	if edited.Params["total_try"] != expected || edited.ConfirmToken == initial.ConfirmToken {
		t.Fatalf("incorrect edited proposal: %+v", edited)
	}
	fresh := ask("confirm "+initial.ConfirmToken, "needs_confirmation").Blocks[0].(ui.ConfirmationPrompt)
	if fresh.Params["total_try"] != expected || fresh.ConfirmToken == initial.ConfirmToken {
		t.Fatal("old approval accepted or changed revised amount")
	}
	if !reflect.DeepEqual(before, chat.session.ReadSnapshot()) {
		t.Fatal("edit or old code changed transaction state")
	}
	ask("confirm "+fresh.ConfirmToken, "answered")
	committed := chat.session.ReadSnapshot()
	replay := ask("confirm "+fresh.ConfirmToken, "needs_confirmation").Blocks[0].(ui.ConfirmationPrompt)
	if replay.ConfirmToken == fresh.ConfirmToken || replay.Params["total_try"] != expected {
		t.Fatal("replay failed to reconstruct the completed order")
	}
	if !reflect.DeepEqual(committed, chat.session.ReadSnapshot()) {
		t.Fatal("replay duplicated execution or restored the cart")
	}
	ask("confirm "+replay.ConfirmToken, "answered")
	orders, err := chat.session.ReadSnapshot().OrderStore.ListOrders("u_ok")
	if err != nil {
		t.Fatal(err)
	}
	oldOrders, err := before.OrderStore.ListOrders("u_ok")
	if err != nil {
		t.Fatal(err)
	}
	if len(orders) != len(oldOrders)+2 {
		t.Fatal("two distinct approvals did not create exactly two orders")
	}
}
