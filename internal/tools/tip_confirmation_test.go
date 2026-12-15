package tools

import (
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestTipPrepareGates(t *testing.T) {
	for _, tc := range []struct {
		id      string
		amount  int64
		gate    string
		wantErr bool
	}{
		{"missing", 50, "", true}, {"u_new_o1", 50, "", true},
		{"u_ok_o1", 50, "tip_window_expired", false},
		{"u_ok_o9", 0, "", true}, {"u_ok_o9", 501, "", true},
		{"u_ok_o9", 50, "", false},
	} {
		t.Run(tc.id, func(t *testing.T) {
			s, _ := orderSessionFixture(t)
			before := cancellationState(t, s)
			result, err := s.PrepareTip(tc.id, tc.amount, 1)
			if (err != nil) != tc.wantErr || result.Eligibility.Requirement != tc.gate || result.Payment != nil {
				t.Fatalf("prepare: %+v %v", result, err)
			}
			eligible := !tc.wantErr && tc.gate == ""
			if (result.Confirmation != nil) != eligible || (len(s.pendingTips) != 0) != eligible {
				t.Fatal("wrong confirmation state")
			}
			if before != cancellationState(t, s) {
				t.Fatal("preparation changed transaction state")
			}
		})
	}
	s, _ := orderSessionFixture(t)
	user := s.userStore.usersByID[s.userID]
	user.WalletBalanceTRY = 49
	user.PaymentMethod = false
	s.userStore.usersByID[s.userID] = user
	result, err := s.PrepareTip("u_ok_o9", 50, 1)
	if err != nil || result.Eligibility.Requirement != "sufficient_funds" || result.Confirmation != nil || len(s.pendingTips) != 0 {
		t.Fatal("insufficient funds issued approval")
	}
}

func TestTipInvalidConfirmation(t *testing.T) {
	for _, name := range []string{"fabricated", "same turn", "earlier turn", "expiry boundary", "clock backwards", "changed amount", "changed order", "changed total", "changed split", "foreign session", "changed user", "order token", "cancel token"} {
		t.Run(name, func(t *testing.T) {
			s, now := orderSessionFixture(t)
			proposal, err := s.PrepareTip("u_ok_o9", 50, 1)
			if err != nil {
				t.Fatal(err)
			}
			token, id, amount, turn := proposal.Confirmation.Token, "u_ok_o9", int64(50), uint64(2)
			switch name {
			case "fabricated":
				token = "fabricated"
			case "same turn":
				turn = 1
			case "earlier turn":
				turn = 0
			case "expiry boundary":
				*now = now.Add(5 * time.Minute)
				proposal.Confirmation.ExpiresAt = now.Add(time.Hour)
			case "clock backwards":
				*now = now.Add(-time.Second)
			case "changed amount":
				amount = 60
			case "changed order":
				id = "another"
				s.orderStore.ordersByUserID[s.userID] = append(s.orderStore.ordersByUserID[s.userID], Order{OrderID: id, Status: "received", TotalTRY: 200})
			case "changed total":
				s.orderStore.ordersByUserID[s.userID][0].TotalTRY++
			case "changed split":
				user := s.userStore.usersByID[s.userID]
				user.WalletBalanceTRY = 10
				user.PaymentMethod = true
				s.userStore.usersByID[s.userID] = user
			case "foreign session":
				s, _ = orderSessionFixture(t)
				s.userID = "u_new"
				id = "u_new_tip"
				s.orderStore.ordersByUserID[s.userID] = []Order{{OrderID: id, Status: "received", TotalTRY: 200}}
			case "changed user":
				order := s.orderStore.ordersByUserID[s.userID][0]
				s.userID = "u_new"
				s.orderStore.ordersByUserID[s.userID] = []Order{order}
			case "order token":
				other, err := s.PrepareCart(1)
				if err != nil {
					t.Fatal(err)
				}
				token = other.Confirmation.Token
			case "cancel token":
				other, err := s.PrepareCancellation(id, 1)
				if err != nil {
					t.Fatal(err)
				}
				token = other.Confirmation.Token
			}
			before := cancellationState(t, s)
			result, err := s.ConfirmTip(token, id, amount, turn)
			if err != nil || result.Payment != nil || result.Confirmation == nil || result.Confirmation.Token == token {
				t.Fatalf("invalid token response: %+v %v", result, err)
			}
			if before != cancellationState(t, s) {
				t.Fatal("invalid confirmation charged tip")
			}
		})
	}
}

func TestTipExecutionAdditionalAndReplay(t *testing.T) {
	s, _ := orderSessionFixture(t)
	user := s.userStore.usersByID[s.userID]
	originalUser := user
	user.WalletBalanceTRY = 70
	user.PaymentMethod = true
	s.userStore.usersByID[s.userID] = user
	beforeOrders := s.ReadSnapshot().OrderStore
	beforeCart := s.ReadSnapshot().CartStore
	for i := 0; i < 2; i++ {
		proposal, err := s.PrepareTip("u_ok_o9", 50, uint64(i*3+1))
		if err != nil {
			t.Fatal(err)
		}
		// Editing returned values cannot alter the private approval record.
		proposal.Eligibility.AmountTRY = 1
		result, err := s.ConfirmTip(proposal.Confirmation.Token, "u_ok_o9", 50, uint64(i*3+2))
		if err != nil || result.Payment == nil || result.Confirmation != nil || result.Payment.AmountTRY != 50 {
			t.Fatalf("execute: %+v %v", result, err)
		}
		wantWallet, wantCard := int64(50), int64(0)
		if i == 1 {
			wantWallet, wantCard = 20, 30
		}
		if result.Payment.WalletTRY != wantWallet || result.Payment.CardTRY != wantCard {
			t.Fatal("wrong payment split")
		}
		result.Payment.AmountTRY = 999
		before := cancellationState(t, s)
		replay, err := s.ConfirmTip(proposal.Confirmation.Token, "u_ok_o9", 50, uint64(i*3+3))
		if err != nil || replay.Payment != nil || replay.Confirmation == nil || before != cancellationState(t, s) {
			t.Fatal("replay charged instead of requesting fresh confirmation")
		}
	}
	payments := s.TipPayments()
	if len(payments) != 2 || payments[0].ID == payments[1].ID || payments[0].AmountTRY != 50 || payments[1].AmountTRY != 50 || s.userStore.usersByID[s.userID].WalletBalanceTRY != 0 {
		t.Fatal("second tip overwrote first or charged incorrect amount")
	}
	payments[0].AmountTRY = 1000
	if s.TipPayments()[0].AmountTRY != 50 {
		t.Fatal("payment read exposes mutable state")
	}
	after := s.ReadSnapshot()
	if !reflect.DeepEqual(beforeOrders, after.OrderStore) || !reflect.DeepEqual(beforeCart, after.CartStore) {
		t.Fatal("tip changed order or cart")
	}
	fresh, err := LoadUsers("../../data")
	if err != nil {
		t.Fatal(err)
	}
	original, err := fresh.GetUser(s.userID)
	if err != nil {
		t.Fatal(err)
	}
	if original != originalUser {
		t.Fatal("fixture wallet changed")
	}
}

func TestTipRechecksGates(t *testing.T) {
	for _, name := range []string{"cancelled", "funds", "invalid amount", "expired window"} {
		t.Run(name, func(t *testing.T) {
			s, now := orderSessionFixture(t)
			if name == "expired window" {
				s.orderStore.ordersByUserID[s.userID][0].Status = "delivered"
				s.orderStore.ordersByUserID[s.userID][0].Date = "2026-08-13"
			}
			proposal, err := s.PrepareTip("u_ok_o9", 50, 1)
			if err != nil {
				t.Fatal(err)
			}
			amount := int64(50)
			switch name {
			case "cancelled":
				s.orderStore.ordersByUserID[s.userID][0].Status = "cancelled"
			case "funds":
				user := s.userStore.usersByID[s.userID]
				user.WalletBalanceTRY = 0
				user.PaymentMethod = false
				s.userStore.usersByID[s.userID] = user
			case "invalid amount":
				amount = 0
			case "expired window":
				*now = now.AddDate(0, 0, 1)
			}
			before := cancellationState(t, s)
			result, err := s.ConfirmTip(proposal.Confirmation.Token, "u_ok_o9", amount, 2)
			if (err != nil) != (name == "invalid amount") || result.Payment != nil || result.Confirmation != nil || before != cancellationState(t, s) || len(s.pendingTips) != 0 {
				t.Fatalf("changed gates bypassed: %+v %v", result, err)
			}
		})
	}
}

func TestTipConcurrentConfirmationAndActionIsolation(t *testing.T) {
	s, _ := orderSessionFixture(t)
	proposal, err := s.PrepareTip("u_ok_o9", 50, 1)
	if err != nil {
		t.Fatal(err)
	}
	before := cancellationState(t, s)
	walletBefore := s.userStore.usersByID[s.userID].WalletBalanceTRY
	order, err := s.ConfirmCart(proposal.Confirmation.Token, 2)
	if err != nil || order.Order != nil {
		t.Fatal("tip token placed order")
	}
	cancellation, err := s.ConfirmCancellation(proposal.Confirmation.Token, "u_ok_o9", 2)
	if err != nil || cancellation.Cancelled || before != cancellationState(t, s) {
		t.Fatal("tip token cancelled order")
	}
	var wg sync.WaitGroup
	var successes atomic.Int32
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			result, err := s.ConfirmTip(proposal.Confirmation.Token, "u_ok_o9", 50, 3)
			if err == nil && result.Payment != nil {
				successes.Add(1)
			}
		}()
	}
	wg.Wait()
	if successes.Load() != 1 || len(s.TipPayments()) != 1 || s.userStore.usersByID[s.userID].WalletBalanceTRY != walletBefore-50 {
		t.Fatal("same approval executed more than once")
	}
}

func TestTipConfirmationRequiresClock(t *testing.T) {
	for _, nilClock := range []bool{false, true} {
		s, now := orderSessionFixture(t)
		proposal, err := s.PrepareTip("u_ok_o9", 50, 1)
		if err != nil {
			t.Fatal(err)
		}
		*now = time.Time{}
		if nilClock {
			s.now = nil
		}
		before := cancellationState(t, s)
		result, err := s.ConfirmTip(proposal.Confirmation.Token, "u_ok_o9", 50, 2)
		if err == nil || result.Payment != nil || result.Confirmation != nil || before != cancellationState(t, s) {
			t.Fatal("missing clock authorized payment")
		}
		result, err = s.PrepareTip("u_ok_o9", 50, 3)
		if err == nil || result.Confirmation != nil {
			t.Fatal("missing clock issued approval")
		}
	}
}
