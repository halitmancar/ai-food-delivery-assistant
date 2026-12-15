package tools

import (
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"
)

var ErrOrderItems = errors.New("select menu items and quantities from this restaurant")

var ErrOrderScope = errors.New("choose whether the requested items replace or supplement the existing cart")

// OrderResult contains either a gate, a pending confirmation, or a committed order.
type OrderResult struct {
	Scope          string
	Menu           []MenuItem
	Cart           Cart
	Address        string
	RestaurantName string
	Eligibility    OrderEligibility
	Confirmation   *OrderConfirmation
	Order          *Order
	WalletTRY      int64
	CardTRY        int64
}

// orderExecution records the mock payment split alongside the created order.
type orderExecution struct {
	Order     Order
	WalletTRY int64
	CardTRY   int64
}

// OrderSession owns private fixture copies. Its mutex covers gate checks, token
// consumption, and mock execution together. No write reaches the supplied files.
type OrderSession struct {
	pendingTips     map[string]tipConfirmationRecord
	tipPayments     []TipPayment
	cancellations   map[string]cancellationRecord
	mu              sync.Mutex
	selection       *Cart
	scope           string
	userID          string
	userStore       *UserStore
	cartStore       *CartStore
	restaurantStore *RestaurantStore
	orderStore      *OrderStore
	confirmations   *OrderConfirmations
	now             func() time.Time
	completed       map[string]orderExecution
	lastOrderToken  string
	lastOrderCart   *Cart
}

func LoadOrderSession(dataDir, userID string, now func() time.Time) (*OrderSession, error) {
	userStore, err := LoadUsers(dataDir)
	if err != nil {
		return nil, err
	}
	if _, err := userStore.GetUser(userID); err != nil {
		return nil, err
	}
	cartStore, err := LoadCarts(dataDir)
	if err != nil {
		return nil, err
	}
	if _, err := cartStore.GetCart(userID); err != nil {
		return nil, err
	}
	restaurantStore, err := LoadRestaurants(dataDir)
	if err != nil {
		return nil, err
	}
	orderStore, err := LoadOrders(dataDir)
	if err != nil {
		return nil, err
	}
	if _, err := orderStore.ListOrders(userID); err != nil {
		return nil, err
	}
	return &OrderSession{userID: userID, userStore: userStore, cartStore: cartStore, restaurantStore: restaurantStore, orderStore: orderStore, now: now, confirmations: NewOrderConfirmations(NewCheckout(userStore, restaurantStore), now), completed: make(map[string]orderExecution)}, nil
}

// PrepareCart uses only the existing cart, avoiding replacement/addition ambiguity.
func (s *OrderSession) PrepareCart(turn uint64) (OrderResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.selection = nil
	s.scope = ""
	return s.prepareCart(turn)
}

func (s *OrderSession) prepareCart(turn uint64) (OrderResult, error) {
	cart, err := s.orderSelection()
	if err != nil {
		return OrderResult{}, err
	}
	if len(cart.Items) == 0 || cart.RestaurantID == nil {
		return OrderResult{}, fmt.Errorf("the cart is empty; select items before ordering")
	}
	confirmation, eligibility, err := s.confirmations.Prepare(s.userID, *cart.RestaurantID, cart.Items, turn)
	result := OrderResult{Eligibility: eligibility, Confirmation: confirmation, Cart: cart, Scope: s.scope}
	if result.Scope == "" {
		result.Scope = "existing_cart"
	}
	if confirmation != nil {
		result.Address = s.userStore.usersByID[s.userID].Address
		result.RestaurantName = s.restaurantStore.restaurantsByID[*cart.RestaurantID].Name
		result.Menu = slices.Clone(s.restaurantStore.restaurantsByID[*cart.RestaurantID].Menu)
	}
	return result, err
}

// ConfirmCart is called only on an explicit later-turn confirmation. Invalid
// tokens produce a new proposal (or current gate) without any transaction.
func (s *OrderSession) ConfirmCart(token string, turn uint64) (OrderResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cart, err := s.orderSelection()
	if err != nil {
		return OrderResult{}, err
	}
	if len(cart.Items) == 0 && s.lastOrderCart != nil && token == s.lastOrderToken {
		if err := s.confirmations.attempts.check(s.now()); err != nil {
			return OrderResult{}, err
		}
		s.confirmations.attempts.reject(s.now())
		restaurantID := *s.lastOrderCart.RestaurantID
		s.selection = &Cart{RestaurantID: &restaurantID, Items: slices.Clone(s.lastOrderCart.Items)}
		s.scope = "replace"
		return s.prepareCart(turn)
	}
	if len(cart.Items) == 0 || cart.RestaurantID == nil {
		return OrderResult{}, fmt.Errorf("the cart is empty; no order was placed")
	}
	approval, err := s.confirmations.Consume(token, s.userID, *cart.RestaurantID, cart.Items, turn)
	if err != nil {
		return s.prepareCart(turn)
	}
	// State changes share the session lock; persistence would require a
	// database transaction covering token consumption and execution.
	if _, exists := s.completed[approval.IdempotencyKey]; exists {
		return OrderResult{}, fmt.Errorf("approval was already executed")
	}
	restaurant := s.restaurantStore.restaurantsByID[approval.RestaurantID]
	order := Order{OrderID: "sofra_" + approval.IdempotencyKey, Date: s.now().Format(time.DateOnly), Restaurant: restaurant.Name, TotalTRY: approval.Quote.TotalTRY, Status: "received"}
	user := s.userStore.usersByID[s.userID]
	user.WalletBalanceTRY -= approval.WalletTRY
	s.userStore.usersByID[s.userID] = user
	s.orderStore.ordersByUserID[s.userID] = append(s.orderStore.ordersByUserID[s.userID], order)
	s.cartStore.cartsByUserID[s.userID] = Cart{Items: []CartItem{}}
	s.lastOrderToken = token
	restaurantID := approval.RestaurantID
	s.lastOrderCart = &Cart{RestaurantID: &restaurantID, Items: slices.Clone(approval.Items)}
	s.selection = nil
	s.scope = ""
	s.completed[approval.IdempotencyKey] = orderExecution{Order: order, WalletTRY: approval.WalletTRY, CardTRY: approval.CardTRY}
	return OrderResult{Order: &order, WalletTRY: approval.WalletTRY, CardTRY: approval.CardTRY}, nil
}

// PrepareSelection builds a proposal without editing the stored cart. A nonempty
// cart requires explicit scope; combining restaurants is never silently allowed.
func (s *OrderSession) PrepareSelection(restaurantID string, items []CartItem, scope string, turn uint64) (OrderResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	user, err := s.userStore.GetUser(s.userID)
	if err != nil {
		return OrderResult{}, err
	}
	requirement, err := NewCheckout(s.userStore, s.restaurantStore).checkOrderAvailability(user, restaurantID, items)
	if err != nil || requirement != "" {
		return OrderResult{Eligibility: OrderEligibility{Requirement: requirement}}, err
	}
	if len(items) == 0 {
		return OrderResult{}, ErrOrderItems
	}
	cart, err := s.cartStore.GetCart(s.userID)
	if err != nil {
		return OrderResult{}, err
	}
	if scope == "unspecified" {
		if len(cart.Items) > 0 {
			return OrderResult{}, ErrOrderScope
		}
		scope = "replace"
	}
	if scope != "replace" && scope != "supplement" {
		return OrderResult{}, fmt.Errorf("invalid order scope")
	}
	selection := Cart{RestaurantID: &restaurantID, Items: slices.Clone(items)}
	if scope == "supplement" && len(cart.Items) > 0 {
		if cart.RestaurantID == nil || *cart.RestaurantID != restaurantID {
			return OrderResult{}, fmt.Errorf("%w: the cart belongs to another restaurant, so supplement is unavailable; choose replace or quit", ErrOrderScope)
		}
		selection.Items = append(slices.Clone(cart.Items), items...)
	}
	s.selection = &selection
	s.scope = scope
	return s.prepareCart(turn)
}

func (s *OrderSession) orderSelection() (Cart, error) {
	if s.selection != nil {
		restaurantID := *s.selection.RestaurantID
		return Cart{RestaurantID: &restaurantID, Items: slices.Clone(s.selection.Items)}, nil
	}
	return s.cartStore.GetCart(s.userID)
}

// DiscardOrderApprovals revokes prior codes before interpreting a changed request.
// The guessing budget survives; a failed or ambiguous edit cannot approve old data.
func (s *OrderSession) DiscardOrderApprovals() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.confirmations.mu.Lock()
	defer s.confirmations.mu.Unlock()
	clear(s.confirmations.pending)
}
