package tools

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCartMenuLookup(t *testing.T) {
	dir := filepath.Join("..", "..", "data")
	cartStore, err := LoadCarts(dir)
	if err != nil {
		t.Fatal(err)
	}
	restaurantStore, err := LoadRestaurants(dir)
	if err != nil {
		t.Fatal(err)
	}
	cart, err := cartStore.GetCart("u_ok")
	if err != nil {
		t.Fatal(err)
	}
	if cart.RestaurantID == nil || *cart.RestaurantID != "rst_04" || len(cart.Items) != 2 {
		t.Fatalf("unexpected cart: %+v", cart)
	}
	wantNames := []string{"Patates Kızartması", "Milkshake"}
	wantPrices := []int64{65, 85}
	for i, selected := range cart.Items {
		item, err := restaurantStore.GetMenuItem(*cart.RestaurantID, selected.ItemID)
		if err != nil {
			t.Fatal(err)
		}
		if selected.Qty != 1 || item.Name != wantNames[i] || item.PriceTRY != wantPrices[i] {
			t.Fatalf("unexpected cart/menu match: %+v / %+v", selected, item)
		}
	}

	empty, err := cartStore.GetCart("u_lowbalance")
	if err != nil || empty.RestaurantID != nil || len(empty.Items) != 0 {
		t.Fatalf("expected empty cart, got %+v, error %v", empty, err)
	}
	if _, err := cartStore.GetCart("missing"); err == nil {
		t.Fatal("unknown user must not be treated as an empty cart")
	}
	if _, err := restaurantStore.GetMenu("missing"); err == nil {
		t.Fatal("expected unknown restaurant error")
	}
	if _, err := restaurantStore.GetMenuItem("rst_04", "itm_001"); err == nil {
		t.Fatal("must not resolve an item from another restaurant")
	}
	unavailable, err := restaurantStore.GetMenuItem("rst_01", "itm_003")
	if err != nil || unavailable.Available {
		t.Fatalf("unavailable item must remain visible with its flag: %+v, %v", unavailable, err)
	}
	restricted, err := restaurantStore.GetMenuItem("rst_07", "itm_025")
	if err != nil || !restricted.AgeRestricted {
		t.Fatalf("age restriction was lost: %+v, %v", restricted, err)
	}

	// Slices and pointers need explicit copies to protect stored state.
	cart.Items[0].Qty = 99
	*cart.RestaurantID = "changed"
	again, err := cartStore.GetCart("u_ok")
	if err != nil || again.RestaurantID == nil || *again.RestaurantID != "rst_04" || again.Items[0].Qty != 1 {
		t.Fatalf("returned cart changed stored state: %+v, %v", again, err)
	}
	restaurant, err := restaurantStore.GetRestaurant("rst_04")
	if err != nil {
		t.Fatal(err)
	}
	restaurant.Menu[0].PriceTRY = 0
	restaurant.DeliveryDistricts[0] = "changed"
	stored, err := restaurantStore.GetRestaurant("rst_04")
	if err != nil || stored.Menu[0].PriceTRY != 195 || stored.DeliveryDistricts[0] != "Kadıköy" {
		t.Fatalf("returned restaurant changed stored state: %+v, %v", stored, err)
	}
	menu, err := restaurantStore.GetMenu("rst_04")
	if err != nil {
		t.Fatal(err)
	}
	menu[0].PriceTRY = 0
	item, err := restaurantStore.GetMenuItem("rst_04", "itm_013")
	if err != nil || item.PriceTRY != 195 {
		t.Fatalf("returned menu changed stored state: %+v, %v", item, err)
	}
}

func TestInvalidCartAndRestaurantFiles(t *testing.T) {
	cases := []struct {
		name string
		file string
		data string
	}{
		{"cart malformed", "carts.json", `{`},
		{"cart empty dataset", "carts.json", `{}`},
		{"cart missing restaurant", "carts.json", `{"u":{"restaurant_id":null,"items":[{"item_id":"i","qty":1}]}}`},
		{"cart nonpositive quantity", "carts.json", `{"u":{"restaurant_id":"r","items":[{"item_id":"i","qty":0}]}}`},
		{"restaurant malformed", "restaurants.json", `{`},
		{"restaurant empty dataset", "restaurants.json", `{"restaurants":[]}`},
		{"restaurant negative fee", "restaurants.json", `{"restaurants":[{"id":"r","name":"R","delivery_fee_try":-1}]}`},
		{"restaurant negative minimum", "restaurants.json", `{"restaurants":[{"id":"r","name":"R","min_order_try":-1}]}`},
		{"restaurant duplicate", "restaurants.json", `{"restaurants":[{"id":"r","name":"R"},{"id":"r","name":"R"}]}`},
		{"menu duplicate", "restaurants.json", `{"restaurants":[{"id":"r","name":"R","menu":[{"item_id":"i","name":"I"},{"item_id":"i","name":"I"}]}]}`},
		{"menu negative price", "restaurants.json", `{"restaurants":[{"id":"r","name":"R","menu":[{"item_id":"i","name":"I","price_try":-1}]}]}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, tc.file), []byte(tc.data), 0600); err != nil {
				t.Fatal(err)
			}
			var err error
			if tc.file == "carts.json" {
				_, err = LoadCarts(dir)
			} else {
				_, err = LoadRestaurants(dir)
			}
			if err == nil {
				t.Fatal("expected invalid fixture error")
			}
		})
	}
	if _, err := LoadCarts(t.TempDir()); err == nil {
		t.Fatal("expected missing carts file error")
	}
	if _, err := LoadRestaurants(t.TempDir()); err == nil {
		t.Fatal("expected missing restaurants file error")
	}
}
