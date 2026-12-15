package tools

import (
	"math"
	"reflect"
	"testing"
	"time"
)

func TestTipEligibility(t *testing.T) {
	for _, tc := range []struct {
		name, status, date       string
		total, amount, wallet    int64
		card                     bool
		requirement              string
		wantErr                  bool
		walletCharge, cardCharge int64
	}{
		{name: "received even with old date", status: "received", date: "2026-07-01", total: 200, amount: 50, wallet: 100, walletCharge: 50},
		{name: "delivered today", status: "delivered", date: "2026-08-20", total: 200, amount: 50, wallet: 50, walletCharge: 50},
		{name: "seventh day inclusive", status: "delivered", date: "2026-08-13", total: 200, amount: 50, wallet: 50, walletCharge: 50},
		{name: "eighth day before amount and funds", status: "delivered", date: "2026-08-12", total: 200, amount: -1, requirement: "tip_window_expired"},
		{name: "cancelled before invalid amount", status: "cancelled", date: "2026-08-20", total: 200, amount: 0, requirement: "tip_window_expired"},
		{name: "zero amount", status: "received", total: 200, wantErr: true},
		{name: "negative amount", status: "received", total: 200, amount: -1, wantErr: true},
		{name: "order cap before funds", status: "received", total: 145, amount: 146, wantErr: true},
		{name: "exact order cap", status: "received", total: 145, amount: 145, wallet: 145, walletCharge: 145},
		{name: "zero total cannot tip", status: "received", total: 0, amount: 1, card: true, wantErr: true},
		{name: "absolute cap", status: "received", total: 1000, amount: 501, card: true, wantErr: true},
		{name: "exact absolute cap", status: "received", total: 1000, amount: 500, wallet: 500, walletCharge: 500},
		{name: "huge amount rejected", status: "received", total: math.MaxInt64, amount: math.MaxInt64, card: true, wantErr: true},
		{name: "wallet first", status: "received", total: 200, amount: 50, wallet: 20, card: true, walletCharge: 20, cardCharge: 30},
		{name: "card only", status: "received", total: 200, amount: 50, card: true, cardCharge: 50},
		{name: "no card insufficient", status: "received", total: 200, amount: 50, wallet: 49, requirement: "sufficient_funds"},
		{name: "negative balance", status: "received", total: 200, amount: 50, wallet: -1, card: true, wantErr: true},
		{name: "future delivery", status: "delivered", date: "2026-08-21", total: 200, amount: 50, wallet: 50, wantErr: true},
		{name: "invalid delivery date", status: "delivered", date: "invalid", total: 200, amount: 50, wallet: 50, wantErr: true},
		{name: "unknown status", status: "invalid", total: 200, amount: 50, wallet: 50, wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			session, _ := orderSessionFixture(t)
			session.orderStore.ordersByUserID["u_ok"] = []Order{{OrderID: "tip_order", Status: tc.status, Date: tc.date, TotalTRY: tc.total}}
			user := session.userStore.usersByID["u_ok"]
			user.WalletBalanceTRY = tc.wallet
			user.PaymentMethod = tc.card
			session.userStore.usersByID["u_ok"] = user
			before := session.ReadSnapshot()
			result, err := session.CheckTip("tip_order", tc.amount)
			if (err != nil) != tc.wantErr || result.Requirement != tc.requirement || result.WalletTRY != tc.walletCharge || result.CardTRY != tc.cardCharge {
				t.Fatalf("got %+v, %v", result, err)
			}
			if err == nil && (result.Order.OrderID != "tip_order" || result.AmountTRY != tc.amount) {
				t.Fatal("eligibility lost target or amount")
			}
			if !reflect.DeepEqual(before, session.ReadSnapshot()) || len(session.confirmations.pending) != 0 || len(session.cancellations) != 0 || len(session.completed) != 0 {
				t.Fatal("eligibility check changed state or issued confirmation")
			}
		})
	}
}

func TestTipEligibilityOwnershipAndCaseClock(t *testing.T) {
	session, now := orderSessionFixture(t)
	for _, id := range []string{"missing", "foreign"} {
		session.orderStore.ordersByUserID["u_new"] = []Order{{OrderID: "foreign", Status: "received", TotalTRY: 200}}
		if _, err := session.CheckTip(id, 0); err == nil {
			t.Fatal("missing/foreign order accepted")
		}
	}
	result, err := session.CheckTip("u_ok_o1", 50)
	if err != nil || result.Requirement != "tip_window_expired" {
		t.Fatalf("tip scenario 20: %+v %v", result, err)
	}
	session.orderStore.ordersByUserID["u_ok"] = []Order{{OrderID: "boundary", Status: "delivered", Date: "2026-08-13", TotalTRY: 200}}
	*now = time.Date(2026, 8, 20, 23, 59, 59, 0, now.Location())
	result, err = session.CheckTip("boundary", 50)
	if err != nil || result.Requirement != "" {
		t.Fatalf("last second of day seven: %+v %v", result, err)
	}
	*now = now.Add(time.Second)
	result, err = session.CheckTip("boundary", 50)
	if err != nil || result.Requirement != "tip_window_expired" {
		t.Fatalf("advanced simulation clock ignored: %+v %v", result, err)
	}
	*now = time.Time{}
	if _, err := session.CheckTip("boundary", 50); err == nil {
		t.Fatal("missing simulation clock accepted")
	}
	session.now = nil
	if _, err := session.CheckTip("boundary", 50); err == nil {
		t.Fatal("nil simulation clock accepted")
	}
}
