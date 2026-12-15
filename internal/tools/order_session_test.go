package tools

import (
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"
)

func orderSessionFixture(t *testing.T) (*OrderSession, *time.Time) {
	t.Helper()
	now := time.Date(2026, 8, 20, 12, 0, 0, 0, time.FixedZone("case", 10800))
	session, err := LoadOrderSession("../../data", "u_ok", func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	return session, &now
}

func TestOrderSessionCommitAndReplay(t *testing.T) {
	session, _ := orderSessionFixture(t)
	userBefore := session.userStore.usersByID["u_ok"]
	countBefore := len(session.orderStore.ordersByUserID["u_ok"])
	files := make(map[string][]byte)
	for _, name := range []string{"users.json", "orders.json", "carts.json", "restaurants.json"} {
		data, err := os.ReadFile(filepath.Join("../../data", name))
		if err != nil {
			t.Fatal(err)
		}
		files[name] = data
	}
	proposal, err := session.PrepareCart(1)
	if err != nil || proposal.Confirmation == nil {
		t.Fatalf("prepare: %+v %v", proposal, err)
	}
	// The displayed selection is a copy, not writable application state.
	proposal.Cart.Items[0].Qty = 999
	if session.cartStore.cartsByUserID["u_ok"].Items[0].Qty == 999 {
		t.Fatal("proposal shares cart storage")
	}
	result, err := session.ConfirmCart(proposal.Confirmation.Token, 2)
	if err != nil || result.Order == nil || result.Order.TotalTRY != 175 || result.Order.Status != "received" {
		t.Fatalf("commit: %+v %v", result, err)
	}
	if session.userStore.usersByID["u_ok"].WalletBalanceTRY != userBefore.WalletBalanceTRY-result.WalletTRY || result.WalletTRY+result.CardTRY != 175 || len(session.orderStore.ordersByUserID["u_ok"]) != countBefore+1 || len(session.cartStore.cartsByUserID["u_ok"].Items) != 0 || session.cartStore.cartsByUserID["u_ok"].RestaurantID != nil || len(session.completed) != 1 {
		t.Fatal("incorrect transaction state")
	}
	for _, execution := range session.completed {
		if execution.Order != *result.Order || execution.WalletTRY != result.WalletTRY || execution.CardTRY != result.CardTRY {
			t.Fatal("payment ledger mismatch")
		}
	}
	beforeReplay := session.ReadSnapshot()
	if replay, err := session.ConfirmCart(proposal.Confirmation.Token, 3); err != nil || replay.Order != nil || replay.Confirmation == nil || replay.Confirmation.Token == proposal.Confirmation.Token {
		t.Fatal("replay succeeded")
	}
	if !reflect.DeepEqual(beforeReplay, session.ReadSnapshot()) {
		t.Fatal("replay changed transaction state")
	}
	if len(session.orderStore.ordersByUserID["u_ok"]) != countBefore+1 || len(session.completed) != 1 {
		t.Fatal("replay duplicated order")
	}
	for name, before := range files {
		after, err := os.ReadFile(filepath.Join("../../data", name))
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(before, after) {
			t.Fatalf("fixture changed: %s", name)
		}
	}
}

func TestOrderSessionReplayRechecksGates(t *testing.T) {
	session, _ := orderSessionFixture(t)
	proposal, err := session.PrepareCart(1)
	if err != nil {
		t.Fatal(err)
	}
	if result, err := session.ConfirmCart(proposal.Confirmation.Token, 2); err != nil || result.Order == nil {
		t.Fatal("initial order failed")
	}
	user := session.userStore.usersByID["u_ok"]
	user.District = "not served"
	session.userStore.usersByID["u_ok"] = user
	before := session.ReadSnapshot()
	result, err := session.ConfirmCart(proposal.Confirmation.Token, 3)
	if err != nil || result.Eligibility.Requirement != "out_of_service_area" || result.Confirmation != nil || result.Order != nil {
		t.Fatalf("replay skipped current gate: %+v %v", result, err)
	}
	if !reflect.DeepEqual(before, session.ReadSnapshot()) {
		t.Fatal("blocked replay changed state")
	}
}

func TestOrderSessionInvalidConfirmationDoesNotExecute(t *testing.T) {
	for _, name := range []string{"fabricated", "expired", "same turn", "changed cart", "changed price", "blocked"} {
		t.Run(name, func(t *testing.T) {
			session, now := orderSessionFixture(t)
			proposal, err := session.PrepareCart(1)
			if err != nil {
				t.Fatal(err)
			}
			token := proposal.Confirmation.Token
			turn := uint64(2)
			switch name {
			case "fabricated":
				token = "abc123"
			case "expired":
				*now = now.Add(5 * time.Minute)
			case "same turn":
				turn = 1
			case "changed cart":
				cart := session.cartStore.cartsByUserID["u_ok"]
				cart.Items[0].Qty++
				session.cartStore.cartsByUserID["u_ok"] = cart
			case "changed price":
				r := session.restaurantStore.restaurantsByID["rst_04"]
				for i := range r.Menu {
					r.Menu[i].PriceTRY++
				}
				session.restaurantStore.restaurantsByID["rst_04"] = r
			case "blocked":
				u := session.userStore.usersByID["u_ok"]
				u.District = "outside"
				session.userStore.usersByID["u_ok"] = u
			}
			userBefore := session.userStore.usersByID["u_ok"]
			cartBefore, err := session.cartStore.GetCart("u_ok")
			if err != nil {
				t.Fatal(err)
			}
			ordersBefore, err := session.orderStore.ListOrders("u_ok")
			if err != nil {
				t.Fatal(err)
			}
			result, err := session.ConfirmCart(token, turn)
			if err != nil || result.Order != nil {
				t.Fatalf("invalid confirmation result: %+v %v", result, err)
			}
			if name == "blocked" {
				if result.Confirmation != nil || result.Eligibility.Requirement != "out_of_service_area" {
					t.Fatal("blocked confirmation emitted")
				}
			} else if result.Confirmation == nil || result.Confirmation.Token == token {
				t.Fatal("fresh confirmation missing")
			}
			ordersAfter, err := session.orderStore.ListOrders("u_ok")
			if err != nil {
				t.Fatal(err)
			}
			if session.userStore.usersByID["u_ok"] != userBefore || !reflect.DeepEqual(session.cartStore.cartsByUserID["u_ok"], cartBefore) || !reflect.DeepEqual(ordersBefore, ordersAfter) || len(session.completed) != 0 {
				t.Fatal("invalid token changed transaction state")
			}
		})
	}
}

func TestOrderSessionConcurrentConfirmation(t *testing.T) {
	session, _ := orderSessionFixture(t)
	proposal, err := session.PrepareCart(1)
	if err != nil {
		t.Fatal(err)
	}
	before := len(session.orderStore.ordersByUserID["u_ok"])
	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); session.ConfirmCart(proposal.Confirmation.Token, 2) }()
	}
	wg.Wait()
	if len(session.completed) != 1 || len(session.orderStore.ordersByUserID["u_ok"]) != before+1 {
		t.Fatal("concurrent confirmation duplicated transaction")
	}
}
