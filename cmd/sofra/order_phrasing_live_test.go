package main

import (
	"bytes"
	"context"
	"net/http"
	"os"
	"reflect"
	"testing"
	"time"

	"sofra/internal/ui"
)

func TestLiveNamedOrderPhrasing(t *testing.T) {
	if os.Getenv("SOFRA_LIVE_REGRESSION") != "1" {
		t.Skip("set SOFRA_LIVE_REGRESSION=1 to spend API credit")
	}
	encoder, err := ui.NewEncoder("../../schema/ui_spec.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, question := range []string{
		"order 1 tiramisu and 1 energy drink from Pizza Locale",
		"order a tiramisu and an energy drink from Pizza Locale",
	} {
		t.Run(question, func(t *testing.T) {
			chat, err := newConversation(testConfig(t), "u_ok", &http.Client{Timeout: 60 * time.Second})
			if err != nil {
				t.Fatal(err)
			}
			ask := func(q, decision string) ui.Response {
				t.Helper()
				response, err := chat.respond(context.Background(), q)
				if err != nil || response.Audit.Decision != decision {
					t.Fatalf("unexpected decision: %+v %v", response, err)
				}
				var out bytes.Buffer
				if err := encoder.Encode(&out, response); err != nil {
					t.Fatal(err)
				}
				return response
			}
			before := chat.session.ReadSnapshot()
			ask(question, "clarify")
			if chat.scopeChoice == nil || chat.scopeChoice.RestaurantID != "rst_02" {
				t.Fatal("did not resolve items to Pizza Locale before requesting cart scope")
			}
			wanted := map[string]int{"itm_007": 1, "itm_008": 1}
			for _, item := range chat.scopeChoice.Items {
				if wanted[item.ItemID] != item.Qty {
					t.Fatalf("wrong selected item: %+v", item)
				}
				delete(wanted, item.ItemID)
			}
			if len(wanted) != 0 {
				t.Fatal("selection omitted requested item")
			}
			if !reflect.DeepEqual(before, chat.session.ReadSnapshot()) {
				t.Fatal("selection modified state")
			}
			prompt := ask("replace", "needs_confirmation").Blocks[0].(ui.ConfirmationPrompt)
			placed := ask("confirm "+prompt.ConfirmToken, "answered").Blocks[0].(ui.OrderSummary)
			if placed.TotalTRY != 205 {
				t.Fatalf("wrong order total: %d", placed.TotalTRY)
			}
			after := chat.session.ReadSnapshot()
			user, err := after.UserStore.GetUser("u_ok")
			if err != nil {
				t.Fatal(err)
			}
			beforeUser, err := before.UserStore.GetUser("u_ok")
			if err != nil {
				t.Fatal(err)
			}
			cart, err := after.CartStore.GetCart("u_ok")
			if err != nil {
				t.Fatal(err)
			}
			order, err := after.OrderStore.GetOrder("u_ok", placed.OrderID)
			if err != nil || order.TotalTRY != 205 || order.Restaurant != "Pizza Locale" || user.WalletBalanceTRY != beforeUser.WalletBalanceTRY-205 || len(cart.Items) != 0 {
				t.Fatal("execution does not match selected order")
			}
		})
	}
}
