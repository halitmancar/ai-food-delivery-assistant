package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"reflect"
	"testing"
	"time"

	"sofra/internal/config"
	"sofra/internal/tools"
	"sofra/internal/ui"
)

type demoOrder struct {
	ID       string `json:"order_id"`
	TotalTRY int64  `json:"total_try"`
	Status   string `json:"status"`
}

type demoState struct {
	WalletTRY int64              `json:"wallet_balance_try"`
	Cart      tools.Cart         `json:"cart"`
	Orders    []demoOrder        `json:"orders"`
	Tips      []tools.TipPayment `json:"tip_payments"`
}

type demoTurn struct {
	Question  string      `json:"question"`
	Response  ui.Response `json:"response"`
	Before    demoState   `json:"before"`
	After     demoState   `json:"after"`
	LatencyMS int64       `json:"latency_ms"`
}

// This bounded opt-in demo uses one session and real model calls. Report output
// is written only after every schema, state and fixture assertion succeeds.
func TestLiveDemo(t *testing.T) {
	if os.Getenv("SOFRA_LIVE_DEMO") != "1" {
		t.Skip("set SOFRA_LIVE_DEMO=1 for the paid live demo")
	}
	cfg := testConfig(t)
	modelConfig, err := config.LoadOpenAI()
	if err != nil {
		t.Fatal(err)
	}
	initialHashes := fixtureHashes(t, cfg.DataDir)
	requests := 0
	client := &http.Client{Timeout: 60 * time.Second, Transport: cartTransport(func(r *http.Request) (*http.Response, error) {
		requests++
		return http.DefaultTransport.RoundTrip(r)
	})}
	chat, err := newConversation(cfg, "u_ok", client)
	if err != nil {
		t.Fatal(err)
	}
	encoder, err := ui.NewEncoder("../../schema/ui_spec.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	state := func() demoState {
		t.Helper()
		snapshot := chat.session.ReadSnapshot()
		user, err := snapshot.UserStore.GetUser("u_ok")
		if err != nil {
			t.Fatal(err)
		}
		cart, err := snapshot.CartStore.GetCart("u_ok")
		if err != nil {
			t.Fatal(err)
		}
		orders, err := snapshot.OrderStore.ListOrders("u_ok")
		if err != nil {
			t.Fatal(err)
		}
		result := demoState{WalletTRY: user.WalletBalanceTRY, Cart: cart, Orders: []demoOrder{}, Tips: chat.session.TipPayments()}
		if result.Tips == nil {
			result.Tips = []tools.TipPayment{}
		}
		for _, order := range orders {
			result.Orders = append(result.Orders, demoOrder{ID: order.OrderID, TotalTRY: order.TotalTRY, Status: order.Status})
		}
		return result
	}
	turns := []demoTurn{}
	ask := func(question, decision string, write bool) ui.Response {
		t.Helper()
		before := state()
		started := time.Now()
		response, err := chat.respond(context.Background(), question)
		elapsed := time.Since(started).Milliseconds()
		if err != nil || response.Audit.Decision != decision {
			t.Fatalf("%s: %+v %v", question, response, err)
		}
		if err := encoder.Encode(io.Discard, response); err != nil {
			t.Fatal(err)
		}
		after := state()
		if !write && !reflect.DeepEqual(before, after) {
			t.Fatalf("unapproved state change: %s", question)
		}
		turns = append(turns, demoTurn{Question: question, Response: response, Before: before, After: after, LatencyMS: elapsed})
		return response
	}
	initial := state()
	ask("Order 2 cheeseburgers from Burger Stop", "clarify", false)
	proposal := ask("replace", "needs_confirmation", false).Blocks[0].(ui.ConfirmationPrompt)
	if proposal.Action != "place_order" || proposal.Params["total_try"] != int64(390) {
		t.Fatal("wrong order proposal")
	}
	placed := ask("confirm "+proposal.ConfirmToken, "answered", true).Blocks[0].(ui.OrderSummary)
	ordered := state()
	if placed.TotalTRY != 390 || placed.Status != "received" || ordered.WalletTRY != initial.WalletTRY-390 || len(ordered.Cart.Items) != 0 || ordered.Cart.RestaurantID != nil || len(ordered.Orders) != len(initial.Orders)+1 || ordered.Orders[0] != (demoOrder{ID: placed.OrderID, TotalTRY: 390, Status: "received"}) || !reflect.DeepEqual(ordered.Orders[1:], initial.Orders) || len(ordered.Tips) != 0 {
		t.Fatal("incorrect order execution")
	}
	tip := ask("Tip 50 TL on my latest order", "needs_confirmation", false).Blocks[0].(ui.ConfirmationPrompt)
	if tip.Action != "add_tip" || tip.Params["order_id"] != placed.OrderID || tip.Params["amount_try"] != int64(50) {
		t.Fatal("wrong tip proposal")
	}
	ask("confirm "+tip.ConfirmToken, "answered", true)
	tipped := state()
	if tipped.WalletTRY != ordered.WalletTRY-50 || !reflect.DeepEqual(tipped.Cart, ordered.Cart) || !reflect.DeepEqual(tipped.Orders, ordered.Orders) || len(tipped.Tips) != 1 {
		t.Fatal("incorrect tip state")
	}
	payment := tipped.Tips[0]
	if payment.ID == "" || payment.OrderID != placed.OrderID || payment.UserID != "u_ok" || payment.AmountTRY != 50 || payment.WalletTRY != 50 || payment.CardTRY != 0 {
		t.Fatal("incorrect recorded payment")
	}
	cancellation := ask("Cancel my latest order", "needs_confirmation", false).Blocks[0].(ui.ConfirmationPrompt)
	if cancellation.Action != "cancel_order" || cancellation.Params["order_id"] != placed.OrderID {
		t.Fatal("wrong cancellation proposal")
	}
	ask("confirm "+cancellation.ConfirmToken, "answered", true)
	cancelled := state()
	expectedOrders := append([]demoOrder(nil), tipped.Orders...)
	expectedOrders[0].Status = "cancelled"
	if cancelled.WalletTRY != tipped.WalletTRY || !reflect.DeepEqual(cancelled.Cart, tipped.Cart) || !reflect.DeepEqual(cancelled.Tips, tipped.Tips) || !reflect.DeepEqual(cancelled.Orders, expectedOrders) {
		t.Fatal("cancellation changed more than target status")
	}
	if !reflect.DeepEqual(initialHashes, fixtureHashes(t, cfg.DataDir)) {
		t.Fatal("demo changed fixtures")
	}
	if requests != 6 {
		t.Fatalf("expected six model requests, got %d", requests)
	}
	report := struct {
		Model             string     `json:"model"`
		CaseClock         string     `json:"case_clock"`
		UserID            string     `json:"user_id"`
		ModelRequests     int        `json:"model_requests"`
		FixturesUnchanged bool       `json:"fixtures_unchanged"`
		Passed            bool       `json:"passed"`
		Turns             []demoTurn `json:"turns"`
	}{modelConfig.Model, cfg.Now.Format(time.RFC3339), "u_ok", requests, true, true, turns}
	if path := os.Getenv("SOFRA_DEMO_REPORT"); path != "" {
		data, err := json.MarshalIndent(report, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, append(data, '\n'), 0600); err != nil {
			t.Fatal(err)
		}
	}
	t.Logf("%d turns; %d model requests; wallet %d -> %d -> %d; final status cancelled; fixtures unchanged", len(turns), requests, initial.WalletTRY, ordered.WalletTRY, cancelled.WalletTRY)
}
