package tools

import (
	"errors"
	"reflect"
	"testing"
	"time"
)

func TestNamedOrderScope(t *testing.T) {
	for _, tt := range []struct {
		scope string
		total int64
	}{{"replace", 390}, {"supplement", 540}} {
		t.Run(tt.scope, func(t *testing.T) {
			session, _ := orderSessionFixture(t)
			cart, err := session.cartStore.GetCart("u_ok")
			if err != nil {
				t.Fatal(err)
			}
			count := len(session.orderStore.ordersByUserID["u_ok"])
			items := []CartItem{{ItemID: "itm_013", Qty: 2}}
			if proposal, err := session.PrepareSelection("rst_04", items, "unspecified", 1); !errors.Is(err, ErrOrderScope) || proposal.Confirmation != nil || len(session.confirmations.pending) != 0 {
				t.Fatal("ambiguous order received token")
			}
			proposal, err := session.PrepareSelection("rst_04", items, tt.scope, 2)
			if err != nil || proposal.Confirmation == nil || proposal.Eligibility.Quote.TotalTRY != tt.total {
				t.Fatalf("proposal: %+v %v", proposal, err)
			}
			if !reflect.DeepEqual(cart, session.cartStore.cartsByUserID["u_ok"]) || len(session.orderStore.ordersByUserID["u_ok"]) != count {
				t.Fatal("proposal changed cart/orders")
			}
			items[0].Qty = 999
			result, err := session.ConfirmCart(proposal.Confirmation.Token, 3)
			if err != nil || result.Order == nil || result.Order.TotalTRY != tt.total {
				t.Fatalf("confirmation: %+v %v", result, err)
			}
			if len(session.orderStore.ordersByUserID["u_ok"]) != count+1 {
				t.Fatal("wrong order count")
			}
			if result, err := session.ConfirmCart(proposal.Confirmation.Token, 4); err != nil || result.Order != nil || result.Confirmation == nil || result.Confirmation.Token == proposal.Confirmation.Token {
				t.Fatal("named-order replay executed")
			}
		})
	}
}

func TestNamedOrderCannotCombineRestaurants(t *testing.T) {
	session, _ := orderSessionFixture(t)
	proposal, err := session.PrepareSelection("rst_02", []CartItem{{ItemID: "itm_005", Qty: 1}}, "supplement", 1)
	if !errors.Is(err, ErrOrderScope) || proposal.Confirmation != nil || len(session.confirmations.pending) != 0 {
		t.Fatal("cross-restaurant supplement accepted")
	}
}

func TestNamedOrderGatesForEmptyCart(t *testing.T) {
	for _, tt := range []struct{ user, item, gate string }{{"u_lowbalance", "itm_023", "sufficient_funds"}, {"u_unverified", "itm_025", "age_18_plus"}} {
		t.Run(tt.user, func(t *testing.T) {
			_, now := orderSessionFixture(t)
			session, err := LoadOrderSession("../../data", tt.user, func() time.Time { return *now })
			if err != nil {
				t.Fatal(err)
			}
			before := session.userStore.usersByID[tt.user]
			result, err := session.PrepareSelection("rst_07", []CartItem{{ItemID: tt.item, Qty: 1}}, "unspecified", 1)
			if err != nil || result.Eligibility.Requirement != tt.gate || result.Confirmation != nil || len(session.completed) != 0 || session.userStore.usersByID[tt.user] != before {
				t.Fatalf("gate: %+v %v", result, err)
			}
		})
	}
}

func TestExistingCartReplacesPendingNamedSelection(t *testing.T) {
	session, _ := orderSessionFixture(t)
	named, err := session.PrepareSelection("rst_04", []CartItem{{ItemID: "itm_013", Qty: 2}}, "replace", 1)
	if err != nil || named.Confirmation == nil {
		t.Fatalf("prepare named selection: %v", err)
	}
	cart, err := session.PrepareCart(2)
	if err != nil || cart.Confirmation == nil || cart.Eligibility.Quote.TotalTRY != 175 {
		t.Fatalf("existing cart retained pending named items: %+v %v", cart, err)
	}
	result, err := session.ConfirmCart(named.Confirmation.Token, 3)
	if err != nil || result.Order != nil || result.Confirmation == nil || result.Eligibility.Quote.TotalTRY != 175 {
		t.Fatal("changed selection did not require a fresh cart approval")
	}
}

func TestNamedOrderChecksBeforeClarification(t *testing.T) {
	for _, tc := range []struct {
		name, user, restaurant, gate string
		items                        []CartItem
		wantErr                      error
	}{
		{"restaurant outside area", "u_new", "rst_07", "out_of_service_area", nil, nil},
		{"area before unavailable", "u_new", "rst_07", "out_of_service_area", []CartItem{{ItemID: "missing", Qty: 1}}, nil},
		{"unavailable before scope", "u_ok", "rst_01", "item_unavailable", []CartItem{{ItemID: "itm_003", Qty: 1}}, nil},
		{"missing item before scope", "u_ok", "rst_04", "item_unavailable", []CartItem{{ItemID: "missing", Qty: 1}}, nil},
		{"serviceable restaurant needs items", "u_ok", "rst_04", "", nil, ErrOrderItems},
		{"minimum waits for scope", "u_ok", "rst_04", "", []CartItem{{ItemID: "itm_015", Qty: 1}}, ErrOrderScope},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, now := orderSessionFixture(t)
			session, err := LoadOrderSession("../../data", tc.user, func() time.Time { return *now })
			if err != nil {
				t.Fatal(err)
			}
			before := session.ReadSnapshot()
			result, err := session.PrepareSelection(tc.restaurant, tc.items, "unspecified", 1)
			if !errors.Is(err, tc.wantErr) || result.Eligibility.Requirement != tc.gate || result.Confirmation != nil || result.Order != nil {
				t.Fatalf("result=%+v err=%v", result, err)
			}
			if !reflect.DeepEqual(before, session.ReadSnapshot()) || len(session.confirmations.pending) != 0 || len(session.completed) != 0 || len(session.TipPayments()) != 0 || session.selection != nil {
				t.Fatal("blocked or incomplete selection changed state or issued approval")
			}
		})
	}
}
