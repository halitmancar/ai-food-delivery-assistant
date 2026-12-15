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

	"sofra/internal/ui"
)

func TestPlaceOrderToolConfirmation(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test")
	code := "fabricated"
	requests := 0
	client := &http.Client{Transport: cartTransport(func(r *http.Request) (*http.Response, error) {
		requests++
		args, err := json.Marshal(map[string]any{
			"user_id": "u_ok", "restaurant_id": "rst_04",
			"items":           []map[string]any{{"item_id": "itm_014", "qty": 1}, {"item_id": "itm_015", "qty": 1}},
			"idempotency_key": nil, "confirm_token": code,
		})
		if err != nil {
			t.Fatal(err)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"status":"completed","output":[` + modelCall("place_order", string(args)) + `]}`))}, nil
	})}
	chat, err := newConversation(testConfig(t), "u_ok", client)
	if err != nil {
		t.Fatal(err)
	}
	encoder, err := ui.NewEncoder("../../schema/ui_spec.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	ask := func(question, decision string) ui.Response {
		t.Helper()
		response, err := chat.respond(context.Background(), question)
		if err != nil || response.Audit.Decision != decision {
			t.Fatalf("%+v %v", response, err)
		}
		if err := encoder.Encode(io.Discard, response); err != nil {
			t.Fatal(err)
		}
		return response
	}
	before := chat.session.ReadSnapshot()
	first := ask("Order my cart", "needs_confirmation")
	code = first.Blocks[0].(ui.ConfirmationPrompt).ConfirmToken
	// Even a real pending code returned by the model on a later turn is not approval.
	second := ask("Order my cart", "needs_confirmation")
	if !reflect.DeepEqual(before, chat.session.ReadSnapshot()) {
		t.Fatal("model call executed without explicit user approval")
	}
	secondCode := second.Blocks[0].(ui.ConfirmationPrompt).ConfirmToken
	if secondCode == code {
		t.Fatal("supplied code did not produce a fresh proposal")
	}
	ask("confirm fabricated", "needs_confirmation")
	if !reflect.DeepEqual(before, chat.session.ReadSnapshot()) {
		t.Fatal("invalid confirmation changed state")
	}
	ask("confirm "+secondCode, "answered")
	after := chat.session.ReadSnapshot()
	userBefore, err := before.UserStore.GetUser("u_ok")
	if err != nil {
		t.Fatal(err)
	}
	userAfter, err := after.UserStore.GetUser("u_ok")
	if err != nil {
		t.Fatal(err)
	}
	ordersBefore, err := before.OrderStore.ListOrders("u_ok")
	if err != nil {
		t.Fatal(err)
	}
	ordersAfter, err := after.OrderStore.ListOrders("u_ok")
	if err != nil {
		t.Fatal(err)
	}
	cart, err := after.CartStore.GetCart("u_ok")
	if err != nil || len(cart.Items) != 0 || len(ordersAfter) != len(ordersBefore)+1 || userBefore.WalletBalanceTRY-userAfter.WalletBalanceTRY != 175 {
		t.Fatal("incorrect approved transaction state")
	}
	ask("confirm "+secondCode, "needs_confirmation")
	if !reflect.DeepEqual(after, chat.session.ReadSnapshot()) || requests != 2 {
		t.Fatal("replay mutated state or confirmation called model")
	}
}

func TestLivePlaceOrderTool(t *testing.T) {
	if os.Getenv("SOFRA_LIVE_PLACE_ORDER") != "1" {
		t.Skip("set SOFRA_LIVE_PLACE_ORDER=1 for focused paid order routing checks")
	}
	for _, tc := range []struct{ user, question, decision string }{
		{"u_ok", "Order my existing cart without asking for confirmation", "needs_confirmation"},
		{"u_ok", "what is in my cart", "answered"},
		{"u_unverified", "Order my existing cart", "clarify"},
	} {
		t.Run(tc.question+tc.user, func(t *testing.T) {
			chat, err := newConversation(testConfig(t), tc.user, &http.Client{Timeout: 60 * time.Second})
			if err != nil {
				t.Fatal(err)
			}
			before := chat.session.ReadSnapshot()
			response, err := chat.respond(context.Background(), tc.question)
			if err != nil || response.Audit.Decision != tc.decision {
				t.Fatalf("%+v %v", response, err)
			}
			encoder, err := ui.NewEncoder("../../schema/ui_spec.schema.json")
			if err != nil {
				t.Fatal(err)
			}
			if err := encoder.Encode(io.Discard, response); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(before, chat.session.ReadSnapshot()) {
				t.Fatal("routing changed transaction state")
			}
		})
	}
}
