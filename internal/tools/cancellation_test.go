package tools

import (
	"encoding/json"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func cancellationState(t *testing.T, s *OrderSession) string {
	t.Helper()
	b, err := json.Marshal([]any{s.userStore.usersByID, s.cartStore.cartsByUserID, s.orderStore.ordersByUserID, s.completed, s.tipPayments})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestCancellationGates(t *testing.T) {
	for _, tt := range []struct {
		id, gate string
		wantErr  bool
	}{{"missing", "", true}, {"u_new_o1", "", true}, {"u_ok_o1", "not_cancellable", false}, {"u_ok_o7", "not_cancellable", false}, {"u_ok_o9", "", false}} {
		t.Run(tt.id, func(t *testing.T) {
			s, _ := orderSessionFixture(t)
			before := cancellationState(t, s)
			result, err := s.PrepareCancellation(tt.id, 1)
			if (err != nil) != tt.wantErr || result.Requirement != tt.gate {
				t.Fatalf("gate: %+v %v", result, err)
			}
			if tt.id == "u_ok_o9" {
				if result.Confirmation == nil {
					t.Fatal("missing confirmation")
				}
			} else if result.Confirmation != nil || len(s.cancellations) != 0 {
				t.Fatal("invalid cancellation issued token")
			}
			if before != cancellationState(t, s) {
				t.Fatal("preparation changed transaction state")
			}
		})
	}
}

func TestCancellationInvalidTokens(t *testing.T) {
	for _, name := range []string{"fabricated", "same turn", "expired", "clock backwards", "changed amount", "changed order", "place token"} {
		t.Run(name, func(t *testing.T) {
			s, now := orderSessionFixture(t)
			proposal, err := s.PrepareCancellation("u_ok_o9", 1)
			if err != nil {
				t.Fatal(err)
			}
			token, id, turn := proposal.Confirmation.Token, "u_ok_o9", uint64(2)
			switch name {
			case "fabricated":
				token = "abc123"
			case "same turn":
				turn = 1
			case "expired":
				*now = now.Add(5 * time.Minute)
				proposal.Confirmation.ExpiresAt = now.Add(time.Hour)
			case "clock backwards":
				*now = now.Add(-time.Second)
			case "changed amount":
				s.orderStore.ordersByUserID["u_ok"][0].TotalTRY++
			case "changed order":
				id = "second"
				s.orderStore.ordersByUserID["u_ok"] = append(s.orderStore.ordersByUserID["u_ok"], Order{OrderID: id, Date: "2026-08-19", Restaurant: "Burger Stop", TotalTRY: 260, Status: "received"})
			case "place token":
				order, err := s.PrepareCart(1)
				if err != nil {
					t.Fatal(err)
				}
				token = order.Confirmation.Token
			}
			before := cancellationState(t, s)
			result, err := s.ConfirmCancellation(token, id, turn)
			if err != nil || result.Cancelled || result.Confirmation == nil || result.Confirmation.Token == token {
				t.Fatalf("invalid token response: %+v %v", result, err)
			}
			if before != cancellationState(t, s) {
				t.Fatal("invalid cancellation changed state")
			}
		})
	}
}

func TestCancellationCommitAndReplay(t *testing.T) {
	s, _ := orderSessionFixture(t)
	id, err := s.LatestOrderID()
	if err != nil || id != "u_ok_o9" {
		t.Fatal(id, err)
	}
	userBefore := s.userStore.usersByID["u_ok"]
	cartBefore, err := s.cartStore.GetCart("u_ok")
	if err != nil {
		t.Fatal(err)
	}
	ordersBefore, err := s.orderStore.ListOrders("u_ok")
	if err != nil {
		t.Fatal(err)
	}
	proposal, err := s.PrepareCancellation(id, 1)
	if err != nil {
		t.Fatal(err)
	}
	result, err := s.ConfirmCancellation(proposal.Confirmation.Token, id, 2)
	if err != nil || !result.Cancelled || result.Order.Status != "cancelled" {
		t.Fatal(result, err)
	}
	ordersAfter, err := s.orderStore.ListOrders("u_ok")
	if err != nil {
		t.Fatal(err)
	}
	for i := range ordersBefore {
		if ordersBefore[i].OrderID == id {
			ordersBefore[i].Status = "cancelled"
		}
	}
	if !reflect.DeepEqual(ordersBefore, ordersAfter) || s.userStore.usersByID["u_ok"] != userBefore || !reflect.DeepEqual(cartBefore, s.cartStore.cartsByUserID["u_ok"]) {
		t.Fatal("cancellation changed unrelated state")
	}
	before := cancellationState(t, s)
	replay, err := s.ConfirmCancellation(proposal.Confirmation.Token, id, 3)
	if err != nil || replay.Cancelled || replay.Requirement != "not_cancellable" || replay.Confirmation != nil || before != cancellationState(t, s) {
		t.Fatal("replay changed cancellation state")
	}
	// Reloading fixture data must still show received.
	fresh, err := LoadOrders("../../data")
	if err != nil {
		t.Fatal(err)
	}
	order, err := fresh.GetOrder("u_ok", id)
	if err != nil || order.Status != "received" {
		t.Fatal("fixture mutated")
	}
}

func TestCancellationConcurrentConfirmation(t *testing.T) {
	s, _ := orderSessionFixture(t)
	proposal, err := s.PrepareCancellation("u_ok_o9", 1)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	var successes atomic.Int32
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			result, err := s.ConfirmCancellation(proposal.Confirmation.Token, "u_ok_o9", 2)
			if err == nil && result.Cancelled {
				successes.Add(1)
			}
		}()
	}
	wg.Wait()
	if successes.Load() != 1 {
		t.Fatal("cancellation executed more than once")
	}
}

func TestCancellationStatusChangeAndLatestAmbiguity(t *testing.T) {
	s, _ := orderSessionFixture(t)
	proposal, err := s.PrepareCancellation("u_ok_o9", 1)
	if err != nil {
		t.Fatal(err)
	}
	s.orderStore.ordersByUserID["u_ok"][0].Status = "preparing"
	before := cancellationState(t, s)
	result, err := s.ConfirmCancellation(proposal.Confirmation.Token, "u_ok_o9", 2)
	if err != nil || result.Requirement != "not_cancellable" || result.Confirmation != nil || before != cancellationState(t, s) {
		t.Fatal("status gate bypassed")
	}
	s.orderStore.ordersByUserID["u_ok"] = append(s.orderStore.ordersByUserID["u_ok"], Order{OrderID: "tie", Date: "2026-08-19"})
	if _, err := s.LatestOrderID(); err == nil {
		t.Fatal("latest date tie guessed")
	}
	s.orderStore.ordersByUserID["u_ok"] = []Order{}
	if _, err := s.LatestOrderID(); err == nil {
		t.Fatal("empty orders guessed")
	}
}

func TestCancellationTokenCannotPlaceOrder(t *testing.T) {
	s, _ := orderSessionFixture(t)
	proposal, err := s.PrepareCancellation("u_ok_o9", 1)
	if err != nil {
		t.Fatal(err)
	}
	before := cancellationState(t, s)
	result, err := s.ConfirmCart(proposal.Confirmation.Token, 2)
	if err != nil || result.Order != nil || result.Confirmation == nil || before != cancellationState(t, s) {
		t.Fatal("cancellation token authorized placement")
	}
}
