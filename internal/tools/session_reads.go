package tools

import "slices"

// SessionReads is an independent snapshot for one model-read workflow. Network
// calls do not hold the session lock or expose mutable transaction state.
type SessionReads struct {
	UserStore       *UserStore
	CartStore       *CartStore
	RestaurantStore *RestaurantStore
	OrderStore      *OrderStore
}

func (s *OrderSession) ReadSnapshot() SessionReads {
	s.mu.Lock()
	defer s.mu.Unlock()
	cart := s.cartStore.cartsByUserID[s.userID]
	cart.Items = slices.Clone(cart.Items)
	if cart.RestaurantID != nil {
		id := *cart.RestaurantID
		cart.RestaurantID = &id
	}
	restaurantsByID := make(map[string]Restaurant, len(s.restaurantStore.restaurantsByID))
	for id, restaurant := range s.restaurantStore.restaurantsByID {
		restaurant.Menu = slices.Clone(restaurant.Menu)
		restaurant.DeliveryDistricts = slices.Clone(restaurant.DeliveryDistricts)
		restaurantsByID[id] = restaurant
	}
	return SessionReads{
		UserStore:       &UserStore{usersByID: map[string]User{s.userID: s.userStore.usersByID[s.userID]}},
		CartStore:       &CartStore{cartsByUserID: map[string]Cart{s.userID: cart}},
		RestaurantStore: &RestaurantStore{restaurantsByID: restaurantsByID},
		OrderStore:      &OrderStore{ordersByUserID: map[string][]Order{s.userID: slices.Clone(s.orderStore.ordersByUserID[s.userID])}},
	}
}
