package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"sofra/internal/tools"
	"sofra/internal/ui"
)

func TestChatTipConfirmationAndChangedAmount(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test")
	outputs := []string{
		modelMessage(`{"decision":"ADD_TIP"}`), modelCall("add_tip", `{"user_id":"u_ok","target":"id","order_id":"u_ok_o9","amount_try":50,"confirm_token":null}`),
		modelCall("list_orders", `{"user_id":"u_ok"}`),
		modelMessage(`{"decision":"ADD_TIP"}`), modelCall("add_tip", `{"user_id":"u_ok","target":"id","order_id":"u_ok_o9","amount_try":60,"confirm_token":null}`),
		modelMessage(`{"decision":"LIST_TIPS"}`), modelMessage(`{"decision":"LIST_TIPS"}`),
	}
	calls := 0
	client := &http.Client{Transport: cartTransport(func(r *http.Request) (*http.Response, error) {
		if calls >= len(outputs) {
			t.Fatal("unexpected model call during confirmation")
		}
		body := `{"status":"completed","output":[` + outputs[calls] + `]}`
		calls++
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
	before := chat.session.ReadSnapshot()
	first := ask("Tip 50 TL on u_ok_o9", "needs_confirmation").Blocks[0].(ui.ConfirmationPrompt)
	ask("Show my orders", "answered")
	if !reflect.DeepEqual(before, chat.session.ReadSnapshot()) || len(chat.session.TipPayments()) != 0 {
		t.Fatal("proposal/read charged tip")
	}
	second := ask("Tip 60 TL on u_ok_o9", "needs_confirmation").Blocks[0].(ui.ConfirmationPrompt)
	if first.ConfirmToken == second.ConfirmToken {
		t.Fatal("changed amount reused approval")
	}
	fresh := ask("confirm "+first.ConfirmToken, "needs_confirmation").Blocks[0].(ui.ConfirmationPrompt)
	if len(chat.session.TipPayments()) != 0 || fresh.Params["amount_try"] != int64(60) {
		t.Fatal("old approval charged changed amount")
	}
	history := ask("show my tips", "answered")
	if history.Audit.Intent != "list_tips" || !strings.Contains(history.Blocks[0].(ui.Text).Markdown, "no confirmed tips") || chat.pendingAction != "add_tip" {
		t.Fatal("history included unconfirmed tip or lost pending approval")
	}
	ask("confirm "+fresh.ConfirmToken, "answered")
	payments := chat.session.TipPayments()
	if len(payments) != 1 || payments[0].AmountTRY != 60 || payments[0].WalletTRY != 60 {
		t.Fatal("incorrect executed tip")
	}
	history = ask("show my tips", "answered")
	if len(history.Blocks) != 1 || !strings.Contains(history.Blocks[0].(ui.Text).Markdown, payments[0].ID) {
		t.Fatal("confirmed tip missing from history")
	}
	ask("confirm "+fresh.ConfirmToken, "refused")
	if calls != len(outputs) || len(chat.session.TipPayments()) != 1 {
		t.Fatal("confirmation called model or replay charged")
	}
}

func TestTipUISchema(t *testing.T) {
	encoder, err := ui.NewEncoder("../../schema/ui_spec.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		result   tools.TipResult
		err      error
		decision string
	}{
		{tools.TipResult{}, fmt.Errorf("invalid amount"), "refused"},
		{tools.TipResult{Eligibility: tools.TipEligibility{Requirement: "tip_window_expired"}}, nil, "blocked"},
		{tools.TipResult{Eligibility: tools.TipEligibility{Requirement: "sufficient_funds"}}, nil, "blocked"},
		{tools.TipResult{}, nil, "refused"},
	} {
		response := tipUI("u_ok", tc.result, tc.err)
		if response.Audit.Decision != tc.decision || response.Audit.Intent != "add_tip" {
			t.Fatal("incorrect audit")
		}
		var out bytes.Buffer
		if err := encoder.Encode(&out, response); err != nil {
			t.Fatal(err)
		}
	}
}

func TestSingleQuestionTipFlow(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test")
	outputs := []string{modelMessage(`{"decision":"ADD_TIP"}`), modelCall("add_tip", `{"user_id":"u_ok","target":"id","order_id":"u_ok_o9","amount_try":50,"confirm_token":null}`)}
	calls := 0
	client := &http.Client{Transport: cartTransport(func(r *http.Request) (*http.Response, error) {
		if calls >= len(outputs) {
			t.Fatal("single-question tip repeated routing or called model to confirm")
		}
		body := `{"status":"completed","output":[` + outputs[calls] + `]}`
		calls++
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	encoder, err := ui.NewEncoder("../../schema/ui_spec.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	read := false
	input := orderInput(func(p []byte) (int, error) {
		if read {
			return 0, io.EOF
		}
		read = true
		var proposal struct {
			Blocks []struct {
				Token string `json:"confirm_token"`
			}
		}
		if err := json.Unmarshal(output.Bytes(), &proposal); err != nil {
			t.Fatal(err)
		}
		if len(proposal.Blocks) != 1 || proposal.Blocks[0].Token == "" {
			t.Fatal("missing tip confirmation")
		}
		return copy(p, "confirm "+proposal.Blocks[0].Token+"\n"), nil
	})
	if err := runLLMQuestion(context.Background(), testConfig(t), "u_ok", "Tip 50 TL on u_ok_o9", client, input, &output, encoder); err != nil {
		t.Fatal(err)
	}
	decoder := json.NewDecoder(&output)
	for _, decision := range []string{"needs_confirmation", "answered"} {
		var response struct{ Audit ui.Audit }
		if err := decoder.Decode(&response); err != nil {
			t.Fatal(err)
		}
		if response.Audit.Intent != "add_tip" || response.Audit.Decision != decision {
			t.Fatal("wrong tip audit")
		}
	}
	if calls != 2 {
		t.Fatal("wrong model request count")
	}
}

func TestTipHistoryUI(t *testing.T) {
	encoder, err := ui.NewEncoder("../../schema/ui_spec.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	when := time.Date(2026, 8, 20, 12, 0, 0, 0, time.FixedZone("case", 3*60*60))
	payments := []tools.TipPayment{
		{ID: "first", UserID: "u_ok", OrderID: "order-a", AmountTRY: 50, WalletTRY: 20, CardTRY: 30, CreatedAt: when},
		{ID: "second", UserID: "u_ok", OrderID: "order-b", AmountTRY: 25, WalletTRY: 25, CreatedAt: when.Add(time.Minute)},
	}
	before := append([]tools.TipPayment(nil), payments...)
	response := tipHistoryUI("u_ok", payments)
	if response.Audit.Intent != "list_tips" || response.Audit.Decision != "answered" || len(response.Blocks) != 2 {
		t.Fatal("invalid tip history")
	}
	expected := []string{
		"Mock tip: 25 TL for order order-b. Wallet: 25 TL; card: 0 TL. Recorded: 2026-08-20T12:01:00+03:00. Payment ID: second.",
		"Mock tip: 50 TL for order order-a. Wallet: 20 TL; card: 30 TL. Recorded: 2026-08-20T12:00:00+03:00. Payment ID: first.",
	}
	for i, block := range response.Blocks {
		if block.(ui.Text).Markdown != expected[i] {
			t.Fatal("history changed payment facts or ordering")
		}
	}
	if !reflect.DeepEqual(before, payments) {
		t.Fatal("renderer changed stored payments")
	}
	for _, r := range []ui.Response{response, tipHistoryUI("u_new", nil)} {
		var out bytes.Buffer
		if err := encoder.Encode(&out, r); err != nil {
			t.Fatal(err)
		}
	}
}

func TestStandaloneTipHistoryStartsEmpty(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test")
	calls := 0
	client := &http.Client{Transport: cartTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"status":"completed","output":[` + modelMessage(`{"decision":"LIST_TIPS"}`) + `]}`))}, nil
	})}
	response, err := llmResponse(context.Background(), testConfig(t), "u_ok", "show my tips", client)
	if err != nil || calls != 1 || response.Audit.Intent != "list_tips" || !strings.Contains(response.Blocks[0].(ui.Text).Markdown, "no confirmed tips in this session") {
		t.Fatalf("unexpected standalone history: %+v %v", response, err)
	}
}
