package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"sofra/internal/tools"
	"sofra/internal/ui"
)

func TestCartResponses(t *testing.T) {
	encoder, err := ui.NewEncoder(filepath.Join("..", "..", "schema", "ui_spec.schema.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, userID := range []string{"u_ok", "u_new", "u_lowbalance", "u_unverified", "missing"} {
		t.Run(userID, func(t *testing.T) {
			response, err := cartResponse(filepath.Join("..", "..", "data"), userID)
			if (err != nil) != (userID == "missing") {
				t.Fatalf("unexpected error: %v", err)
			}
			var output bytes.Buffer
			if err := encoder.Encode(&output, response); err != nil {
				t.Fatalf("response violates supplied schema: %v", err)
			}
			if response.Audit.UserID != userID || response.Audit.Intent != "view_cart" || len(response.Blocks) != 1 {
				t.Fatalf("unexpected response: %+v", response)
			}
			if userID == "missing" {
				if _, ok := response.Blocks[0].(ui.Error); !ok || response.Audit.Decision != "refused" {
					t.Fatalf("expected error with refused decision: %+v", response)
				}
				return
			}
			if response.Audit.Decision != "answered" {
				t.Fatalf("unexpected decision: %s", response.Audit.Decision)
			}
			if userID == "u_lowbalance" || userID == "u_unverified" {
				block, ok := response.Blocks[0].(ui.Text)
				if !ok || block.Markdown != "Your cart is empty." {
					t.Fatalf("unexpected empty-cart block: %+v", response.Blocks[0])
				}
				return
			}
			block, ok := response.Blocks[0].(ui.CartSummary)
			if !ok {
				t.Fatalf("expected cart summary: %+v", response.Blocks[0])
			}
			if userID == "u_ok" {
				if block.RestaurantName != "Burger Stop" || block.ETAMin != 30 || block.RestaurantID != "rst_04" || block.SubtotalTRY != 150 || block.DeliveryFeeTRY != 25 || block.TotalTRY != 175 || block.MinOrderTRY != 100 || !block.MeetsMinimum {
					t.Fatalf("incorrect cart quote: %+v", block)
				}
				if len(block.Items) != 2 || block.Items[0] != (ui.CartItem{Name: "Patates Kızartması", Qty: 1, PriceTRY: 65}) || block.Items[1] != (ui.CartItem{Name: "Milkshake", Qty: 1, PriceTRY: 85}) {
					t.Fatalf("incorrect cart items: %+v", block.Items)
				}
			} else if block.RestaurantName != "Köfteci Ramiz" || block.ETAMin != 25 || block.RestaurantID != "rst_01" || block.TotalTRY != 360 || block.DeliveryFeeTRY != 0 || len(block.Items) != 1 || block.Items[0].Qty != 2 || block.Items[0].PriceTRY != 180 {
				t.Fatalf("incorrect multi-quantity cart: %+v", block)
			}
		})
	}
}

func TestCartResponseUsesCurrentData(t *testing.T) {
	dataDir := t.TempDir()
	for _, name := range []string{"users.json", "carts.json", "restaurants.json"} {
		data, err := os.ReadFile(filepath.Join("..", "..", "data", name))
		if err != nil {
			t.Fatal(err)
		}
		if name == "restaurants.json" {
			var document struct {
				Restaurants []tools.Restaurant `json:"restaurants"`
			}
			if err := json.Unmarshal(data, &document); err != nil {
				t.Fatal(err)
			}
			for i := range document.Restaurants {
				restaurant := &document.Restaurants[i]
				if restaurant.ID == "rst_04" {
					restaurant.Name = "Updated restaurant"
					restaurant.ETAMin = 42
					restaurant.MinOrderTRY = 200
					for j := range restaurant.Menu {
						if restaurant.Menu[j].ItemID == "itm_014" {
							restaurant.Menu[j].PriceTRY = 70
						}
					}
				}
			}
			data, err = json.Marshal(document)
			if err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(filepath.Join(dataDir, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	response, err := cartResponse(dataDir, "u_ok")
	if err != nil {
		t.Fatal(err)
	}
	block := response.Blocks[0].(ui.CartSummary)
	if block.RestaurantName != "Updated restaurant" || block.ETAMin != 42 || block.Items[0].PriceTRY != 70 || block.SubtotalTRY != 155 || block.TotalTRY != 180 || block.MeetsMinimum {
		t.Fatalf("response did not reflect updated data: %+v", block)
	}
	if err := os.WriteFile(filepath.Join(dataDir, "restaurants.json"), []byte(`{`), 0600); err != nil {
		t.Fatal(err)
	}
	response, err = cartResponse(dataDir, "u_ok")
	if err == nil || response.Audit.Decision != "refused" {
		t.Fatalf("expected data error: %+v, %v", response, err)
	}
	encoder, err := ui.NewEncoder(filepath.Join("..", "..", "schema", "ui_spec.schema.json"))
	if err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	if err := encoder.Encode(&output, response); err != nil {
		t.Fatal(err)
	}
}
