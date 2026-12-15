package tools

import (
	"fmt"
	"slices"
)

// OrderEligibility is a read-only check, not authorization to execute an order.
// An empty Requirement with no error means all gates passed. Quote is absent
// when a gate stops the check before pricing. Payment amounts are whole TL.
type OrderEligibility struct {
	Requirement string
	Quote       *CheckoutQuote
	WalletTRY   int64
	CardTRY     int64
}

// CheckOrder stops at the first failed gate in the required order.
// The caller must still obtain and validate separate-turn confirmation.
func (c *Checkout) CheckOrder(userID, restaurantID string, items []CartItem) (OrderEligibility, error) {
	user, err := c.userStore.GetUser(userID)
	if err != nil {
		return OrderEligibility{}, err
	}
	requirement, err := c.checkOrderAvailability(user, restaurantID, items)
	if err != nil || requirement != "" {
		return OrderEligibility{Requirement: requirement}, err
	}
	if len(items) == 0 {
		return OrderEligibility{}, fmt.Errorf("cannot order an empty selection")
	}
	ageRestricted := false
	for _, cartItem := range items {
		menuItem, err := c.restaurantStore.GetMenuItem(restaurantID, cartItem.ItemID)
		if err != nil {
			return OrderEligibility{}, err
		}
		ageRestricted = ageRestricted || menuItem.AgeRestricted
	}
	// Check every item's availability before the age gate, regardless of item order.
	if ageRestricted && !user.AgeVerified {
		return OrderEligibility{Requirement: "age_18_plus"}, nil
	}
	quote, err := c.QuoteCheckout(userID, restaurantID, items)
	if err != nil {
		return OrderEligibility{}, fmt.Errorf("quote order: %w", err)
	}
	result := OrderEligibility{Quote: &quote}
	if !quote.MeetsMinimum {
		result.Requirement = "min_order"
		return result, nil
	}
	result.WalletTRY, result.CardTRY, err = splitPayment(user, quote.TotalTRY)
	if err == errInsufficientFunds {
		result.Requirement = "sufficient_funds"
		return result, nil
	}
	if err != nil {
		return OrderEligibility{}, err
	}

	return result, nil
}

// These checks do not depend on whether the requested items replace or supplement
// the cart. Empty items allow a restaurant-only request to check delivery first.
func (c *Checkout) checkOrderAvailability(user User, restaurantID string, items []CartItem) (string, error) {
	restaurant, err := c.restaurantStore.lookupRestaurant(restaurantID)
	if err != nil {
		return "", err
	}
	if !slices.Contains(restaurant.DeliveryDistricts, user.District) {
		return "out_of_service_area", nil
	}
	for _, cartItem := range items {
		if cartItem.Qty <= 0 {
			return "", fmt.Errorf("quantity for item %q must be positive", cartItem.ItemID)
		}
		menuItem, err := c.restaurantStore.GetMenuItem(restaurantID, cartItem.ItemID)
		if err != nil || !menuItem.Available {
			return "item_unavailable", nil
		}
	}
	return "", nil
}
