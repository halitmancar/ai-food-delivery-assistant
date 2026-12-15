package tools

import (
	"math"
	"reflect"
	"testing"
)

func TestOrderEligibilityGateOrder(t *testing.T) {
	for _, tt := range []struct {
		name                                    string
		district                                string
		unavailable, restricted, verified, card bool
		qty                                     int
		wallet                                  int64
		requirement                             string
		wantQuote                               bool
		walletCharge, cardCharge                int64
	}{
		{name: "area before all other gates", district: "outside", unavailable: true, restricted: true, qty: 1, requirement: "out_of_service_area"},
		{name: "availability before age", district: "D", unavailable: true, restricted: true, qty: 1, requirement: "item_unavailable"},
		{name: "age before minimum and payment", district: "D", restricted: true, qty: 1, requirement: "age_18_plus"},
		{name: "minimum before payment", district: "D", qty: 99, requirement: "min_order", wantQuote: true},
		{name: "delivery fee cannot meet minimum", district: "D", qty: 99, wallet: 200, requirement: "min_order", wantQuote: true},
		{name: "wallet covers subtotal but not total", district: "D", qty: 100, wallet: 100, requirement: "sufficient_funds", wantQuote: true},
		{name: "wallet exact total without card", district: "D", qty: 100, wallet: 130, wantQuote: true, walletCharge: 130},
		{name: "wallet first card remainder", district: "D", qty: 100, wallet: 100, card: true, wantQuote: true, walletCharge: 100, cardCharge: 30},
		{name: "card only", district: "D", qty: 100, card: true, wantQuote: true, cardCharge: 130},
		{name: "wallet exceeds total", district: "D", qty: 100, wallet: 200, card: true, wantQuote: true, walletCharge: 130},
		{name: "below free delivery", district: "D", qty: 249, wallet: 249, requirement: "sufficient_funds", wantQuote: true},
		{name: "free delivery boundary", district: "D", qty: 250, wallet: 250, wantQuote: true, walletCharge: 250},
		{name: "verified restricted item", district: "D", restricted: true, verified: true, qty: 250, wallet: 250, wantQuote: true, walletCharge: 250},
	} {
		t.Run(tt.name, func(t *testing.T) {
			user := User{ID: "u", District: tt.district, WalletBalanceTRY: tt.wallet, PaymentMethod: tt.card, AgeVerified: tt.verified}
			restaurant := Restaurant{ID: "r", DeliveryDistricts: []string{"D"}, MinOrderTRY: 100, DeliveryFeeTRY: 30, Menu: []MenuItem{{ItemID: "i", PriceTRY: 1, Available: !tt.unavailable, AgeRestricted: tt.restricted}}}
			userStore := &UserStore{usersByID: map[string]User{"u": user}}
			restaurantStore := &RestaurantStore{restaurantsByID: map[string]Restaurant{"r": restaurant}}
			before, err := restaurantStore.GetRestaurant("r")
			if err != nil {
				t.Fatal(err)
			}
			items := []CartItem{{ItemID: "i", Qty: tt.qty}}
			result, err := NewCheckout(userStore, restaurantStore).CheckOrder("u", "r", items)
			if err != nil {
				t.Fatal(err)
			}
			if result.Requirement != tt.requirement || (result.Quote != nil) != tt.wantQuote || result.WalletTRY != tt.walletCharge || result.CardTRY != tt.cardCharge {
				t.Fatalf("unexpected result: %+v", result)
			}
			after, err := restaurantStore.GetRestaurant("r")
			if err != nil {
				t.Fatal(err)
			}
			if userStore.usersByID["u"] != user || !reflect.DeepEqual(before, after) || !reflect.DeepEqual(items, []CartItem{{ItemID: "i", Qty: tt.qty}}) {
				t.Fatal("eligibility check mutated state")
			}
		})
	}
}

func TestOrderEligibilityInvalidInputAndItemOrder(t *testing.T) {
	userStore := &UserStore{usersByID: map[string]User{"u": {ID: "u", District: "D", PaymentMethod: true}}}
	restaurantStore := &RestaurantStore{restaurantsByID: map[string]Restaurant{"r": {ID: "r", DeliveryDistricts: []string{"D"}, Menu: []MenuItem{
		{ItemID: "restricted", PriceTRY: 1, Available: true, AgeRestricted: true},
		{ItemID: "unavailable", PriceTRY: 1},
		{ItemID: "huge", PriceTRY: math.MaxInt64, Available: true},
	}}}}
	checkout := NewCheckout(userStore, restaurantStore)
	for _, items := range [][]CartItem{
		{{ItemID: "restricted", Qty: 1}, {ItemID: "unavailable", Qty: 1}},
		{{ItemID: "unavailable", Qty: 1}, {ItemID: "restricted", Qty: 1}},
		{{ItemID: "restricted", Qty: 1}, {ItemID: "missing", Qty: 1}},
	} {
		result, err := checkout.CheckOrder("u", "r", items)
		if err != nil || result.Requirement != "item_unavailable" || result.Quote != nil {
			t.Fatalf("availability must precede age: %+v %v", result, err)
		}
	}
	for _, tt := range []struct {
		user, restaurant string
		items            []CartItem
	}{
		{"missing", "r", nil}, {"u", "missing", nil}, {"u", "r", nil},
		{"u", "r", []CartItem{{ItemID: "restricted", Qty: 0}}},
		{"u", "r", []CartItem{{ItemID: "restricted", Qty: -1}}},
		{"u", "r", []CartItem{{ItemID: "huge", Qty: 2}}},
	} {
		if _, err := checkout.CheckOrder(tt.user, tt.restaurant, tt.items); err == nil {
			t.Fatalf("invalid request accepted: %+v", tt)
		}
	}
	userStore.usersByID["u"] = User{ID: "u", District: "D", WalletBalanceTRY: -1, PaymentMethod: true}
	if _, err := checkout.CheckOrder("u", "r", []CartItem{{ItemID: "huge", Qty: 1}}); err == nil {
		t.Fatal("negative balance accepted")
	}
}

func TestOrderEligibilitySuppliedCart(t *testing.T) {
	userStore, err := LoadUsers("../../data")
	if err != nil {
		t.Fatal(err)
	}
	restaurantStore, err := LoadRestaurants("../../data")
	if err != nil {
		t.Fatal(err)
	}
	cartStore, err := LoadCarts("../../data")
	if err != nil {
		t.Fatal(err)
	}
	cart, err := cartStore.GetCart("u_ok")
	if err != nil {
		t.Fatal(err)
	}
	result, err := NewCheckout(userStore, restaurantStore).CheckOrder("u_ok", *cart.RestaurantID, cart.Items)
	if err != nil || result.Requirement != "" || result.Quote == nil || result.Quote.TotalTRY != 175 || result.WalletTRY+result.CardTRY != 175 {
		t.Fatalf("supplied cart: %+v %v", result, err)
	}
	after, err := cartStore.GetCart("u_ok")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(cart, after) {
		t.Fatal("cart changed")
	}
}
