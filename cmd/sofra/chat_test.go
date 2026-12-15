package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"sofra/internal/ui"
)

func modelMessage(text string) string {
	b, _ := json.Marshal(map[string]any{"type": "message", "content": []any{map[string]string{"type": "output_text", "text": text}}})
	return string(b)
}
func modelCall(name, args string) string {
	b, _ := json.Marshal(map[string]string{"type": "function_call", "call_id": "call_" + name, "name": name, "arguments": args})
	return string(b)
}

func TestChatSharedStateAndReadBetweenConfirmation(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test")
	outputs := []string{
		modelCall("place_order", `{"user_id":"u_ok","restaurant_id":"rst_04","items":[{"item_id":"itm_014","qty":1},{"item_id":"itm_015","qty":1}],"idempotency_key":null,"confirm_token":null}`),
		modelCall("get_cart", `{"user_id":"u_ok"}`), modelCall("get_menu", `{"restaurant_id":"rst_04"}`), modelCall("quote_checkout", `{"user_id":"u_ok","restaurant_id":"rst_04","items":[{"item_id":"itm_014","qty":1},{"item_id":"itm_015","qty":1}]}`),
		modelCall("get_cart", `{"user_id":"u_ok"}`), modelCall("list_orders", `{"user_id":"u_ok"}`),
		modelMessage(`{"decision":"CANCEL_ORDER"}`), modelCall("cancel_order", `{"user_id":"u_ok","target":"latest","order_id":"","confirm_token":null}`), modelCall("list_orders", `{"user_id":"u_ok"}`),
	}
	requests := 0
	client := &http.Client{Transport: cartTransport(func(r *http.Request) (*http.Response, error) {
		if requests >= len(outputs) {
			t.Fatal("unexpected model request")
		}
		body := `{"status":"completed","output":[` + outputs[requests] + `]}`
		requests++
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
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
			t.Fatalf("%s: %+v %v", question, response, err)
		}
		var out bytes.Buffer
		if err := encoder.Encode(&out, response); err != nil {
			t.Fatal(err)
		}
		return response
	}
	before, err := chat.session.ReadSnapshot().UserStore.GetUser("u_ok")
	if err != nil {
		t.Fatal(err)
	}
	proposal := ask("Order my cart", "needs_confirmation").Blocks[0].(ui.ConfirmationPrompt)
	ask("what is in my cart", "answered")
	placed := ask("confirm "+proposal.ConfirmToken, "answered").Blocks[0].(ui.OrderSummary)
	after, err := chat.session.ReadSnapshot().UserStore.GetUser("u_ok")
	if err != nil {
		t.Fatal(err)
	}
	if after.WalletBalanceTRY != before.WalletBalanceTRY-175 {
		t.Fatal("wallet state not shared")
	}
	empty := ask("what is in my cart", "answered").Blocks[0].(ui.Text)
	if empty.Markdown != "Your cart is empty." {
		t.Fatal("cart reloaded from fixture")
	}
	orders := ask("Show my orders", "answered")
	if orders.Blocks[0].(ui.OrderSummary).OrderID != placed.OrderID {
		t.Fatal("new order missing from shared reads")
	}
	cancellation := ask("Cancel my last order", "needs_confirmation").Blocks[0].(ui.ConfirmationPrompt)
	if cancellation.Params["order_id"] != placed.OrderID {
		t.Fatal("cancellation selected fixture order")
	}
	ask("confirm "+cancellation.ConfirmToken, "answered")
	orders = ask("Show my orders", "answered")
	if orders.Blocks[0].(ui.OrderSummary).Status != "cancelled" {
		t.Fatal("cancelled state not visible")
	}
	ask("confirm "+cancellation.ConfirmToken, "refused")
	if requests != len(outputs) {
		t.Fatalf("model requests %d want %d", requests, len(outputs))
	}
}

func TestChatInputLoop(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test")
	requests := 0
	client := &http.Client{Transport: cartTransport(func(r *http.Request) (*http.Response, error) {
		requests++
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"status":"completed","output":[` + modelMessage(`{"decision":"CLARIFY"}`) + `]}`))}, nil
	})}
	encoder, err := ui.NewEncoder("../../schema/ui_spec.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	if err := runChat(context.Background(), testConfig(t), "u_ok", "", client, strings.NewReader("\nBunu yap.\nquit\nignored\n"), &output, encoder); err != nil {
		t.Fatal(err)
	}
	var result struct{ Audit ui.Audit }
	if err := json.Unmarshal(output.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if requests != 1 || result.Audit.Decision != "clarify" {
		t.Fatal("input loop did not skip blank lines or stop at quit")
	}
}
