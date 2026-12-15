package tools

import "testing"

func TestReadSnapshotOwnership(t *testing.T) {
	s, _ := orderSessionFixture(t)
	before := cancellationState(t, s)
	snapshot := s.ReadSnapshot()
	snapshot.UserStore.usersByID["u_ok"] = User{}
	cart := snapshot.CartStore.cartsByUserID["u_ok"]
	cart.Items[0].Qty = 999
	*cart.RestaurantID = "changed"
	snapshot.OrderStore.ordersByUserID["u_ok"][0].Status = "cancelled"
	r := snapshot.RestaurantStore.restaurantsByID["rst_04"]
	r.Menu[0].PriceTRY = 0
	r.DeliveryDistricts[0] = "changed"
	if before != cancellationState(t, s) || s.restaurantStore.restaurantsByID["rst_04"].Menu[0].PriceTRY == 0 {
		t.Fatal("snapshot modified session")
	}
	if _, err := snapshot.UserStore.GetUser("u_new"); err == nil {
		t.Fatal("snapshot exposed another user")
	}
}
