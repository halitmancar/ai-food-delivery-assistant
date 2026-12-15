package tools

import (
	"sort"
	"strings"
)

// RestaurantSummary is the search tool's contract, without mutable menu data.
type RestaurantSummary struct {
	ID             string  `json:"id"`
	Name           string  `json:"name"`
	Cuisine        string  `json:"cuisine"`
	Rating         float64 `json:"rating"`
	District       string  `json:"district"`
	DeliveryFeeTRY int64   `json:"delivery_fee_try"`
	MinOrderTRY    int64   `json:"min_order_try"`
	ETAMin         int     `json:"eta_min"`
}

// SearchRestaurants combines optional filters and sorts by rating, then name/ID.
// nearDistrict means delivery coverage, not the restaurant's physical location.
// Local keyword matching is literal; the agent uses filtered candidates for semantic matching.
func (s *RestaurantStore) SearchRestaurants(q, cuisine, nearDistrict string) []RestaurantSummary {
	q, cuisine, nearDistrict = searchText(q), cuisineName(cuisine), searchText(nearDistrict)
	results := make([]RestaurantSummary, 0)
	for _, restaurant := range s.restaurantsByID {
		if nearDistrict != "" {
			delivers := false
			for _, district := range restaurant.DeliveryDistricts {
				if searchText(district) == nearDistrict {
					delivers = true
					break
				}
			}
			if !delivers {
				continue
			}
		}
		if cuisine != "" && searchText(restaurant.Cuisine) != cuisine {
			continue
		}
		if q != "" {
			candidates := []string{restaurant.Name, restaurant.Cuisine}
			for _, item := range restaurant.Menu {
				candidates = append(candidates, item.Name)
			}
			matches := cuisineName(q) == searchText(restaurant.Cuisine)
			for _, candidate := range candidates {
				if matchesSearchTerms(candidate, q) {
					matches = true
					break
				}
			}
			if !matches {
				continue
			}
		}
		results = append(results, RestaurantSummary{ID: restaurant.ID, Name: restaurant.Name, Cuisine: restaurant.Cuisine, Rating: restaurant.Rating, District: restaurant.District, DeliveryFeeTRY: restaurant.DeliveryFeeTRY, MinOrderTRY: restaurant.MinOrderTRY, ETAMin: restaurant.ETAMin})
	}
	sort.Slice(results, func(i, j int) bool {
		if results[i].Rating != results[j].Rating {
			return results[i].Rating > results[j].Rating
		}
		if results[i].Name != results[j].Name {
			return results[i].Name < results[j].Name
		}
		return results[i].ID < results[j].ID
	})
	return results
}

// Fold common Turkish letters to also accept ASCII district and food names.
func searchText(value string) string {
	return strings.TrimSpace(strings.NewReplacer("ı", "i", "ş", "s", "ğ", "g", "ü", "u", "ö", "o", "ç", "c").Replace(strings.ToLower(value)))
}

func cuisineName(value string) string {
	value = searchText(value)
	// The fixture's pizzerias are labelled Italian, not pizza. This broad alias
	// is a search assumption, not a claim that every Italian restaurant sells pizza.
	if value == "pizza" {
		return "italian"
	}
	return value
}

// Keep words within one named entity so separate dishes cannot form an invented meal.
func matchesSearchTerms(candidate, query string) bool {
	candidate = searchText(candidate)
	for _, term := range strings.Fields(query) {
		if !strings.Contains(candidate, term) {
			return false
		}
	}
	return true
}
