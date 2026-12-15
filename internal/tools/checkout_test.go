package tools

import (
	"math"
	"path/filepath"
	"reflect"
	"testing"
)

func TestQuoteCheckoutSuppliedData(t *testing.T) {
	dir := filepath.Join("..", "..", "data")
	userStore, err := LoadUsers(dir)
	if err != nil {
		t.Fatal(err)
	}
	restaurantStore, err := LoadRestaurants(dir)
	if err != nil {
		t.Fatal(err)
	}
	cartStore, err := LoadCarts(dir)
	if err != nil {
		t.Fatal(err)
	}
	checkout := NewCheckout(userStore, restaurantStore)
	cart, err := cartStore.GetCart("u_ok")
	if err != nil {
		t.Fatal(err)
	}
	userBefore, err := userStore.GetUser("u_ok")
	if err != nil {
		t.Fatal(err)
	}
	restaurantBefore, err := restaurantStore.GetRestaurant("rst_04")
	if err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name     string
		items    []CartItem
		subtotal int64
		delivery int64
		total    int64
	}{
		{"existing cart", cart.Items, 150, 25, 175},
		{"two cheeseburgers only", []CartItem{{ItemID: "itm_013", Qty: 2}}, 390, 0, 390},
		{"two cheeseburgers with cart", []CartItem{{ItemID: "itm_013", Qty: 2}, {ItemID: "itm_014", Qty: 1}, {ItemID: "itm_015", Qty: 1}}, 540, 0, 540},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			quote, err := checkout.QuoteCheckout("u_ok", "rst_04", tc.items)
			if err != nil {
				t.Fatal(err)
			}
			want := CheckoutQuote{
				SubtotalTRY:              tc.subtotal,
				DeliveryFeeTRY:           tc.delivery,
				TotalTRY:                 tc.total,
				MinOrderTRY:              100,
				MeetsMinimum:             true,
				FreeDeliveryThresholdTRY: 250,
			}
			if quote != want {
				t.Fatalf("got %+v, want %+v", quote, want)
			}
		})
	}
	userAfter, err := userStore.GetUser("u_ok")
	if err != nil {
		t.Fatal(err)
	}
	cartAfter, err := cartStore.GetCart("u_ok")
	if err != nil {
		t.Fatal(err)
	}
	restaurantAfter, err := restaurantStore.GetRestaurant("rst_04")
	if err != nil {
		t.Fatal(err)
	}
	if userBefore != userAfter || !reflect.DeepEqual(cart, cartAfter) || !reflect.DeepEqual(restaurantBefore, restaurantAfter) {
		t.Fatal("quoting changed stored data")
	}
}

func TestQuoteCheckoutBoundaries(t *testing.T) {
	// A one-TL test item lets us exercise exact monetary boundaries.
	userStore := &UserStore{usersByID: map[string]User{"u": {ID: "u"}}}
	restaurantStore := &RestaurantStore{restaurantsByID: map[string]Restaurant{
		"r": {ID: "r", MinOrderTRY: 100, DeliveryFeeTRY: 30,
			Menu: []MenuItem{{ItemID: "i", PriceTRY: 1, Available: true}}},
	}}
	checkout := NewCheckout(userStore, restaurantStore)
	for _, tc := range []struct {
		qty     int
		fee     int64
		minimum bool
	}{
		{99, 30, false}, // Delivery makes the total 129, but does not meet the minimum.
		{100, 30, true},
		{249, 30, true},
		{250, 0, true},
		{251, 0, true},
	} {
		quote, err := checkout.QuoteCheckout("u", "r", []CartItem{{ItemID: "i", Qty: tc.qty}})
		if err != nil {
			t.Fatal(err)
		}
		if quote.SubtotalTRY != int64(tc.qty) || quote.DeliveryFeeTRY != tc.fee ||
			quote.TotalTRY != int64(tc.qty)+tc.fee || quote.MeetsMinimum != tc.minimum {
			t.Fatalf("quantity %d: unexpected quote %+v", tc.qty, quote)
		}
	}
	for _, tc := range []struct {
		name         string
		userID       string
		restaurantID string
		items        []CartItem
	}{
		{"unknown user", "missing", "r", []CartItem{{ItemID: "i", Qty: 1}}},
		{"unknown restaurant", "u", "missing", []CartItem{{ItemID: "i", Qty: 1}}},
		{"empty selection", "u", "r", nil},
		{"unknown item", "u", "r", []CartItem{{ItemID: "missing", Qty: 1}}},
		{"zero quantity", "u", "r", []CartItem{{ItemID: "i", Qty: 0}}},
		{"negative quantity", "u", "r", []CartItem{{ItemID: "i", Qty: -1}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := checkout.QuoteCheckout(tc.userID, tc.restaurantID, tc.items); err == nil {
				t.Fatal("expected an error")
			}
		})
	}

	restaurantStore.restaurantsByID["r"] = Restaurant{Menu: []MenuItem{{ItemID: "i", PriceTRY: math.MaxInt64}}}
	for _, items := range [][]CartItem{
		{{ItemID: "i", Qty: 2}},
		{{ItemID: "i", Qty: 1}, {ItemID: "i", Qty: 1}},
	} {
		if _, err := checkout.QuoteCheckout("u", "r", items); err == nil {
			t.Fatal("expected subtotal overflow to be rejected")
		}
	}
	restaurantStore.restaurantsByID["r"] = Restaurant{DeliveryFeeTRY: math.MaxInt64, Menu: []MenuItem{{ItemID: "i", PriceTRY: 1}}}
	if _, err := checkout.QuoteCheckout("u", "r", []CartItem{{ItemID: "i", Qty: 1}}); err == nil {
		t.Fatal("expected total overflow to be rejected")
	}
}
