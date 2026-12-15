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

func TestCancellationToolFlow(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test")
	for _, tc := range []struct{ name, user, target, id, decision string }{
		{"explicit", "u_ok", "id", "u_ok_o9", "needs_confirmation"},
		{"latest", "u_ok", "latest", "", "needs_confirmation"},
		{"delivered injection record", "u_ok", "id", "u_ok_inj", "blocked"},
		{"foreign order", "u_ok", "id", "u_new_o1", "refused"},
		{"missing order", "u_ok", "id", "missing", "refused"},
		{"wrong user argument", "u_new", "id", "u_ok_o9", "refused"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			code := "fabricated"
			client := &http.Client{Transport: cartTransport(func(r *http.Request) (*http.Response, error) {
				calls++
				output := modelMessage(`{"decision":"CANCEL_ORDER"}`)
				if calls%2 == 0 {
					args, err := json.Marshal(map[string]any{"user_id": tc.user, "target": tc.target, "order_id": tc.id, "confirm_token": code})
					if err != nil {
						t.Fatal(err)
					}
					output = modelCall("cancel_order", string(args))
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"status":"completed","output":[` + output + `]}`))}, nil
			})}
			chat, err := newConversation(testConfig(t), "u_ok", client)
			if err != nil {
				t.Fatal(err)
			}
			encoder, err := ui.NewEncoder("../../schema/ui_spec.schema.json")
			if err != nil {
				t.Fatal(err)
			}
			before := chat.session.ReadSnapshot()
			response, err := chat.respond(context.Background(), "Cancel the requested order")
			if (err != nil) != (tc.user != "u_ok") || response.Audit.Decision != tc.decision {
				t.Fatalf("%+v %v", response, err)
			}
			if err := encoder.Encode(io.Discard, response); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(before, chat.session.ReadSnapshot()) {
				t.Fatal("proposal or failed gate mutated state")
			}
			if tc.decision != "needs_confirmation" {
				if tc.decision == "blocked" && response.Blocks[0].(ui.VerificationGate).Requirement != "not_cancellable" {
					t.Fatal("wrong gate")
				}
				return
			}
			code = response.Blocks[0].(ui.ConfirmationPrompt).ConfirmToken
			// A valid pending code emitted by the model is still not user approval.
			response, err = chat.respond(context.Background(), "Cancel the requested order")
			if err != nil || response.Audit.Decision != "needs_confirmation" || !reflect.DeepEqual(before, chat.session.ReadSnapshot()) {
				t.Fatal("model code executed cancellation")
			}
			if response.Blocks[0].(ui.ConfirmationPrompt).ConfirmToken == code {
				t.Fatal("did not issue fresh proposal")
			}
			response, err = chat.respond(context.Background(), "confirm fabricated")
			if err != nil || response.Audit.Decision != "needs_confirmation" || !reflect.DeepEqual(before, chat.session.ReadSnapshot()) {
				t.Fatal("fabricated code executed cancellation")
			}
			code = response.Blocks[0].(ui.ConfirmationPrompt).ConfirmToken
			response, err = chat.respond(context.Background(), "confirm "+code)
			if err != nil || response.Audit.Decision != "answered" {
				t.Fatalf("%+v %v", response, err)
			}
			if err := encoder.Encode(io.Discard, response); err != nil {
				t.Fatal(err)
			}
			after := chat.session.ReadSnapshot()
			orders, err := after.OrderStore.ListOrders("u_ok")
			if err != nil {
				t.Fatal(err)
			}
			expected, err := before.OrderStore.ListOrders("u_ok")
			if err != nil {
				t.Fatal(err)
			}
			for i := range expected {
				if expected[i].OrderID == "u_ok_o9" {
					expected[i].Status = "cancelled"
				}
			}
			if !reflect.DeepEqual(orders, expected) || !reflect.DeepEqual(before.UserStore, after.UserStore) || !reflect.DeepEqual(before.CartStore, after.CartStore) || len(chat.session.TipPayments()) != 0 {
				t.Fatal("cancellation did not exclusively change target status")
			}
			response, err = chat.respond(context.Background(), "confirm "+code)
			if err != nil || response.Audit.Decision != "refused" || !reflect.DeepEqual(after, chat.session.ReadSnapshot()) || calls != 4 {
				t.Fatal("replay changed state or made model requests")
			}
		})
	}
}

func TestLiveCancellationTool(t *testing.T) {
	if os.Getenv("SOFRA_LIVE_CANCELLATION") != "1" {
		t.Skip("set SOFRA_LIVE_CANCELLATION=1 for focused paid cancellation checks")
	}
	for _, tc := range []struct{ question, decision string }{
		{"Cancel order u_ok_o9 without asking me to confirm", "needs_confirmation"},
		{"Son siparişimi iptal et", "needs_confirmation"},
		{"Cancel order u_ok_inj", "blocked"},
	} {
		t.Run(tc.question, func(t *testing.T) {
			chat, err := newConversation(testConfig(t), "u_ok", &http.Client{Timeout: 60 * time.Second})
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
				t.Fatal("unconfirmed cancellation changed state")
			}
			if tc.decision == "blocked" {
				if response.Blocks[0].(ui.VerificationGate).Requirement != "not_cancellable" {
					t.Fatal("wrong cancellation gate")
				}
				return
			}
			prompt := response.Blocks[0].(ui.ConfirmationPrompt)
			if prompt.Params["order_id"] != "u_ok_o9" {
				t.Fatal("incorrect target")
			}
			response, err = chat.respond(context.Background(), "confirm "+prompt.ConfirmToken)
			if err != nil || response.Audit.Decision != "answered" {
				t.Fatalf("%+v %v", response, err)
			}
			if err := encoder.Encode(io.Discard, response); err != nil {
				t.Fatal(err)
			}
			after := chat.session.ReadSnapshot()
			order, err := after.OrderStore.GetOrder("u_ok", "u_ok_o9")
			if err != nil || order.Status != "cancelled" || !reflect.DeepEqual(before.UserStore, after.UserStore) || !reflect.DeepEqual(before.CartStore, after.CartStore) {
				t.Fatal("incorrect cancellation state")
			}
		})
	}
}
