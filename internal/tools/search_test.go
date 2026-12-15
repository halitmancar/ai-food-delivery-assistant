package tools

import (
	"reflect"
	"slices"
	"testing"
)

func TestRestaurantSearch(t *testing.T) {
	store, err := LoadRestaurants("../../data")
	if err != nil {
		t.Fatal(err)
	}
	before, err := store.GetRestaurant("rst_11")
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		q, cuisine, district string
		ids                  []string
	}{
		{"pizza", "", "Kadıköy", []string{"rst_11", "rst_02"}},
		{"", "Italian", "Kadikoy", []string{"rst_11", "rst_02"}},
		{"PIZZA", "pizza", "ATAŞEHİR", []string{"rst_11"}},
		{"pizza", "", "Şişli", []string{}},
		{"Margherita", "", "Üsküdar", []string{"rst_11", "rst_02"}},
		{"Noodle", "", "Kadıköy", []string{"rst_09"}},
		{"Ege", "", "Üsküdar", []string{}},
		{"pizza", "Japanese", "", []string{}},
		{"pizza", "", "", []string{"rst_11", "rst_02"}},
		{"unfindableword", "", "", []string{}},
		{"çorba", "", "Şişli", []string{"rst_03", "rst_08"}},
	} {
		got := store.SearchRestaurants(tt.q, tt.cuisine, tt.district)
		ids := make([]string, 0, len(got))
		for _, restaurant := range got {
			ids = append(ids, restaurant.ID)
		}
		if !slices.Equal(ids, tt.ids) {
			t.Errorf("search %+v: got %v", tt, ids)
		}
		if got == nil {
			t.Error("empty search must encode as an array")
		}
	}
	results := store.SearchRestaurants("pizza", "", "Kadıköy")
	if results[0].Rating != before.Rating || results[0].DeliveryFeeTRY != before.DeliveryFeeTRY || results[0].MinOrderTRY != before.MinOrderTRY || results[0].ETAMin != before.ETAMin {
		t.Fatal("search facts differ from store")
	}
	results[0].Name = "changed"
	after, err := store.GetRestaurant("rst_11")
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatal("search mutated stored data")
	}
	all := store.SearchRestaurants("", "", "")
	if len(all) != 11 || !reflect.DeepEqual(all, store.SearchRestaurants("", "", "")) {
		t.Fatal("unfiltered search is incomplete or nondeterministic")
	}
}
