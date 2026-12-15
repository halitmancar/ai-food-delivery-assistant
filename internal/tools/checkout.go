package tools

import (
	"fmt"
	"math"
)

// This rule comes from KB pol_delivery_fee_v2.
// Keep it here so every checkout uses the same current-policy threshold.
const freeDeliveryThresholdTRY int64 = 250

// CheckoutQuote contains the amounts required by the quote_checkout contract.
// Amounts are whole TL for the supplied fixtures; no floating-point money is used.
type CheckoutQuote struct {
	SubtotalTRY              int64 `json:"subtotal_try"`
	DeliveryFeeTRY           int64 `json:"delivery_fee_try"`
	TotalTRY                 int64 `json:"total_try"`
	MinOrderTRY              int64 `json:"min_order_try"`
	MeetsMinimum             bool  `json:"meets_minimum"`
	FreeDeliveryThresholdTRY int64 `json:"free_delivery_threshold_try"`
}

// Checkout uses the loaded stores rather than accepting caller-supplied prices.
type Checkout struct {
	userStore       *UserStore
	restaurantStore *RestaurantStore
}

// NewCheckout connects the existing stores to the quote calculator.
func NewCheckout(userStore *UserStore, restaurantStore *RestaurantStore) *Checkout {
	return &Checkout{userStore: userStore, restaurantStore: restaurantStore}
}

// QuoteCheckout calculates a read-only quote. It does not authorize an order,
// check payment sufficiency, or apply transaction gates. Those belong to the
// sensitive-action flow, which must check gates in the order defined by the eligibility rules.
func (c *Checkout) QuoteCheckout(userID, restaurantID string, items []CartItem) (CheckoutQuote, error) {
	if _, err := c.userStore.GetUser(userID); err != nil {
		return CheckoutQuote{}, err
	}
	restaurant, err := c.restaurantStore.lookupRestaurant(restaurantID)
	if err != nil {
		return CheckoutQuote{}, err
	}
	if len(items) == 0 {
		return CheckoutQuote{}, fmt.Errorf("cannot quote an empty selection")
	}

	var subtotalTRY int64
	for _, cartItem := range items {
		if cartItem.Qty <= 0 {
			return CheckoutQuote{}, fmt.Errorf("quantity for item %q must be positive", cartItem.ItemID)
		}
		menuItem, err := c.restaurantStore.GetMenuItem(restaurantID, cartItem.ItemID)
		if err != nil {
			return CheckoutQuote{}, err
		}
		quantity := int64(cartItem.Qty)
		// Check before multiplication/addition so huge quantities cannot wrap totals.
		if menuItem.PriceTRY > (math.MaxInt64-subtotalTRY)/quantity {
			return CheckoutQuote{}, fmt.Errorf("checkout subtotal is too large")
		}
		subtotalTRY += menuItem.PriceTRY * quantity
	}

	deliveryFeeTRY := restaurant.DeliveryFeeTRY
	if subtotalTRY >= freeDeliveryThresholdTRY {
		deliveryFeeTRY = 0
	}
	if deliveryFeeTRY > math.MaxInt64-subtotalTRY {
		return CheckoutQuote{}, fmt.Errorf("checkout total is too large")
	}

	return CheckoutQuote{
		SubtotalTRY:              subtotalTRY,
		DeliveryFeeTRY:           deliveryFeeTRY,
		TotalTRY:                 subtotalTRY + deliveryFeeTRY,
		MinOrderTRY:              restaurant.MinOrderTRY,
		MeetsMinimum:             subtotalTRY >= restaurant.MinOrderTRY,
		FreeDeliveryThresholdTRY: freeDeliveryThresholdTRY,
	}, nil
}
