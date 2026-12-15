package tools

import "testing"

func TestSearchDoesNotCombineDifferentDishes(t *testing.T) {
	store, err := LoadRestaurants("../../data")
	if err != nil {
		t.Fatal(err)
	}
	for _, query := range []string{"lamb soup", "salmon soup", "avocado kombucha", "chocolate cake", "vegan cheeseburger", "sugar-free energy drink", "squid rings"} {
		if got := store.SearchRestaurants(query, "", ""); len(got) != 0 {
			t.Errorf("%q matched unsupported dish: %+v", query, got)
		}
	}
}
