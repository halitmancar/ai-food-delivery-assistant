package tools

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
)

// CartItem records the chosen item and quantity. Names and prices come from the menu.
type CartItem struct {
	ItemID string `json:"item_id"`
	Qty    int    `json:"qty"`
}

// Cart belongs to one restaurant. A nil RestaurantID represents JSON null.
type Cart struct {
	RestaurantID *string    `json:"restaurant_id"`
	Items        []CartItem `json:"items"`
}

// CartStore indexes carts by user ID.
type CartStore struct {
	cartsByUserID map[string]Cart
}

// LoadCarts reads the top-level user-ID-to-cart object in carts.json.
func LoadCarts(dataDir string) (*CartStore, error) {
	data, err := os.ReadFile(filepath.Join(dataDir, "carts.json"))
	if err != nil {
		return nil, fmt.Errorf("read carts: %w", err)
	}
	var cartsByUserID map[string]Cart
	if err := json.Unmarshal(data, &cartsByUserID); err != nil {
		return nil, fmt.Errorf("decode carts: %w", err)
	}
	if len(cartsByUserID) == 0 {
		return nil, fmt.Errorf("carts dataset must contain at least one user cart")
	}
	for userID, cart := range cartsByUserID {
		if userID == "" {
			return nil, fmt.Errorf("cart user ID must not be empty")
		}
		if len(cart.Items) > 0 && (cart.RestaurantID == nil || *cart.RestaurantID == "") {
			return nil, fmt.Errorf("cart for %q has items but no restaurant", userID)
		}
		for _, item := range cart.Items {
			if item.ItemID == "" || item.Qty <= 0 {
				return nil, fmt.Errorf("cart for %q has an invalid item ID or quantity", userID)
			}
		}
	}
	return &CartStore{cartsByUserID: cartsByUserID}, nil
}

// GetCart returns an independent copy. A missing cart record is an error,
// distinct from a known user's empty cart.
func (s *CartStore) GetCart(userID string) (Cart, error) {
	cart, exists := s.cartsByUserID[userID]
	if !exists {
		return Cart{}, fmt.Errorf("cart for user %q not found", userID)
	}
	cart.Items = slices.Clone(cart.Items)
	if cart.RestaurantID != nil {
		restaurantID := *cart.RestaurantID
		cart.RestaurantID = &restaurantID
	}
	return cart, nil
}
