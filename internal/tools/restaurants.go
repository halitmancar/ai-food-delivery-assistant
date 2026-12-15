package tools

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
)

// MenuItem contains current menu facts from the restaurant dataset.
// PriceTRY is whole TL for this read-only stage, matching the supplied fixtures.
type MenuItem struct {
	ItemID        string `json:"item_id"`
	Name          string `json:"name"`
	PriceTRY      int64  `json:"price_try"`
	Category      string `json:"category"`
	Available     bool   `json:"available"`
	AgeRestricted bool   `json:"age_restricted"`
}

// Restaurant includes its delivery settings and menu.
type Restaurant struct {
	ID                string     `json:"id"`
	Name              string     `json:"name"`
	Cuisine           string     `json:"cuisine"`
	City              string     `json:"city"`
	Rating            float64    `json:"rating"`
	DeliveryFeeTRY    int64      `json:"delivery_fee_try"`
	MinOrderTRY       int64      `json:"min_order_try"`
	ETAMin            int        `json:"eta_min"`
	District          string     `json:"district"`
	DeliveryDistricts []string   `json:"delivery_districts"`
	Menu              []MenuItem `json:"menu"`
}

// RestaurantStore indexes restaurants by ID.
type RestaurantStore struct {
	restaurantsByID map[string]Restaurant
}

// LoadRestaurants reads the restaurants array inside restaurants.json.
func LoadRestaurants(dataDir string) (*RestaurantStore, error) {
	data, err := os.ReadFile(filepath.Join(dataDir, "restaurants.json"))
	if err != nil {
		return nil, fmt.Errorf("read restaurants: %w", err)
	}
	var document struct {
		Restaurants []Restaurant `json:"restaurants"`
	}
	if err := json.Unmarshal(data, &document); err != nil {
		return nil, fmt.Errorf("decode restaurants: %w", err)
	}
	if len(document.Restaurants) == 0 {
		return nil, fmt.Errorf("restaurants dataset must contain at least one restaurant")
	}

	restaurantStore := &RestaurantStore{restaurantsByID: make(map[string]Restaurant)}
	for _, restaurant := range document.Restaurants {
		if restaurant.ID == "" || restaurant.Name == "" {
			return nil, fmt.Errorf("restaurant ID and name must not be empty")
		}
		if restaurant.DeliveryFeeTRY < 0 || restaurant.MinOrderTRY < 0 {
			return nil, fmt.Errorf("restaurant %q has a negative delivery fee or minimum", restaurant.ID)
		}
		if _, exists := restaurantStore.restaurantsByID[restaurant.ID]; exists {
			return nil, fmt.Errorf("duplicate restaurant ID %q", restaurant.ID)
		}
		seen := make(map[string]bool)
		for _, item := range restaurant.Menu {
			if item.ItemID == "" || item.Name == "" || item.PriceTRY < 0 {
				return nil, fmt.Errorf("restaurant %q has an invalid menu item", restaurant.ID)
			}
			if seen[item.ItemID] {
				return nil, fmt.Errorf("duplicate menu item %q in restaurant %q", item.ItemID, restaurant.ID)
			}
			seen[item.ItemID] = true
		}
		restaurantStore.restaurantsByID[restaurant.ID] = restaurant
	}
	return restaurantStore, nil
}

// GetRestaurant copies slice contents so callers cannot modify stored menu data.
func (s *RestaurantStore) GetRestaurant(restaurantID string) (Restaurant, error) {
	restaurant, err := s.lookupRestaurant(restaurantID)
	if err != nil {
		return Restaurant{}, err
	}
	restaurant.Menu = slices.Clone(restaurant.Menu)
	restaurant.DeliveryDistricts = slices.Clone(restaurant.DeliveryDistricts)
	return restaurant, nil
}

// GetMenu implements the read tool, including unavailable items and their flags.
func (s *RestaurantStore) GetMenu(restaurantID string) ([]MenuItem, error) {
	restaurant, err := s.lookupRestaurant(restaurantID)
	if err != nil {
		return nil, err
	}
	return slices.Clone(restaurant.Menu), nil
}

// GetMenuItem only searches the specified restaurant's menu.
func (s *RestaurantStore) GetMenuItem(restaurantID, itemID string) (MenuItem, error) {
	restaurant, err := s.lookupRestaurant(restaurantID)
	if err != nil {
		return MenuItem{}, err
	}
	for _, item := range restaurant.Menu {
		if item.ItemID == itemID {
			return item, nil
		}
	}
	return MenuItem{}, fmt.Errorf("item %q not found in restaurant %q", itemID, restaurantID)
}

// lookupRestaurant is for internal reads only: its slices share stored data.
// Public getters copy any slices they return to callers.
func (s *RestaurantStore) lookupRestaurant(restaurantID string) (Restaurant, error) {
	restaurant, exists := s.restaurantsByID[restaurantID]
	if !exists {
		return Restaurant{}, fmt.Errorf("restaurant %q not found", restaurantID)
	}
	return restaurant, nil
}
