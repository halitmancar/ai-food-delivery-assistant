package main

import (
	"fmt"

	"sofra/internal/tools"
	"sofra/internal/ui"
)

// cartResponse is the offline cart-view path.
// On failure it returns a schema-valid error response plus a diagnostic error.
func cartResponse(dataDir, userID string) (ui.Response, error) {
	block, err := cartBlock(dataDir, userID)
	return cartResult(userID, block, err)
}

func cartResult(userID string, block ui.Block, err error) (ui.Response, error) {
	response := ui.Response{
		Version: "1",
		Audit:   ui.Audit{UserID: userID, Intent: "view_cart", Decision: "answered"},
	}
	if err != nil {
		response.Audit.Decision = "refused"
		block = ui.Error{
			Type: "error", Code: "cart_unavailable",
			Message: "Unable to load this cart. Check the selected user and application data.",
		}
	}
	response.Blocks = []ui.Block{block}
	return response, err
}

func cartBlock(dataDir, userID string) (ui.Block, error) {
	userStore, err := tools.LoadUsers(dataDir)
	if err != nil {
		return nil, err
	}
	if _, err := userStore.GetUser(userID); err != nil {
		return nil, err
	}
	cartStore, err := tools.LoadCarts(dataDir)
	if err != nil {
		return nil, err
	}
	cart, err := cartStore.GetCart(userID)
	if err != nil {
		return nil, err
	}
	if len(cart.Items) == 0 {
		return ui.Text{Type: "text", Markdown: "Your cart is empty."}, nil
	}
	restaurantStore, err := tools.LoadRestaurants(dataDir)
	if err != nil {
		return nil, err
	}
	restaurant, err := restaurantStore.GetRestaurant(*cart.RestaurantID)
	if err != nil {
		return nil, err
	}
	checkout := tools.NewCheckout(userStore, restaurantStore)
	quote, err := checkout.QuoteCheckout(userID, *cart.RestaurantID, cart.Items)
	if err != nil {
		return nil, fmt.Errorf("quote cart: %w", err)
	}
	return populatedCartBlock(cart, restaurant.Menu, quote, restaurant.Name, restaurant.ETAMin)
}

func populatedCartBlock(cart tools.Cart, menu []tools.MenuItem, quote tools.CheckoutQuote, restaurantName string, etaMin int) (ui.Block, error) {
	// Both callers supply a non-empty cart and its trusted checkout quote.
	restaurantID := *cart.RestaurantID

	items := make([]ui.CartItem, 0, len(cart.Items))
	for _, cartItem := range cart.Items {
		var menuItem tools.MenuItem
		found := false
		for _, candidate := range menu {
			if candidate.ItemID == cartItem.ItemID {
				menuItem, found = candidate, true
				break
			}
		}
		if !found {
			return nil, fmt.Errorf("cart item %q missing from returned menu", cartItem.ItemID)
		}
		items = append(items, ui.CartItem{
			Name: menuItem.Name, Qty: cartItem.Qty, PriceTRY: menuItem.PriceTRY,
		})
	}
	return ui.CartSummary{
		Type: "cart_summary", RestaurantID: restaurantID, Items: items,
		RestaurantName: restaurantName, ETAMin: etaMin,
		SubtotalTRY: quote.SubtotalTRY, DeliveryFeeTRY: quote.DeliveryFeeTRY,
		TotalTRY: quote.TotalTRY, MinOrderTRY: quote.MinOrderTRY,
		MeetsMinimum: quote.MeetsMinimum,
	}, nil
}
