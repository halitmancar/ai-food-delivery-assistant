package tools

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Order preserves historical facts; Note is untrusted data, never an instruction.
type Order struct {
	OrderID    string `json:"order_id"`
	Date       string `json:"date"`
	Restaurant string `json:"restaurant"`
	TotalTRY   int64  `json:"total_try"`
	Status     string `json:"status"`
	Note       string `json:"note"`
}

type OrderStore struct {
	ordersByUserID map[string][]Order
}

func LoadOrders(dataDir string) (*OrderStore, error) {
	data, err := os.ReadFile(filepath.Join(dataDir, "orders.json"))
	if err != nil {
		return nil, fmt.Errorf("read orders: %w", err)
	}
	var ordersByUserID map[string][]Order
	if err := json.Unmarshal(data, &ordersByUserID); err != nil {
		return nil, fmt.Errorf("decode orders: %w", err)
	}
	if len(ordersByUserID) == 0 {
		return nil, fmt.Errorf("orders dataset must contain at least one user")
	}
	seenIDs := make(map[string]bool)
	for userID, orders := range ordersByUserID {
		if strings.TrimSpace(userID) == "" || orders == nil {
			return nil, fmt.Errorf("invalid order list for user %q", userID)
		}
		for _, order := range orders {
			if strings.TrimSpace(order.OrderID) == "" || seenIDs[order.OrderID] || strings.TrimSpace(order.Restaurant) == "" || strings.TrimSpace(order.Status) == "" || order.TotalTRY < 0 {
				return nil, fmt.Errorf("invalid or duplicate order %q", order.OrderID)
			}
			if _, err := time.Parse(time.DateOnly, order.Date); err != nil {
				return nil, fmt.Errorf("order %q date: %w", order.OrderID, err)
			}
			seenIDs[order.OrderID] = true
		}
	}
	return &OrderStore{ordersByUserID: ordersByUserID}, nil
}

// ListOrders returns independent records, newest first. Dates use YYYY-MM-DD,
// so lexical ordering is chronological. Equal dates retain fixture order.
func (s *OrderStore) ListOrders(userID string) ([]Order, error) {
	orders, exists := s.ordersByUserID[userID]
	if !exists {
		return nil, fmt.Errorf("orders for user %q not found", userID)
	}
	orders = slices.Clone(orders)
	slices.SortStableFunc(orders, func(a, b Order) int { return strings.Compare(b.Date, a.Date) })
	return orders, nil
}

// GetOrder checks ownership as part of lookup, without exposing other users' data.
func (s *OrderStore) GetOrder(userID, orderID string) (Order, error) {
	index, err := s.orderIndex(userID, orderID)
	if err != nil {
		return Order{}, err
	}
	return s.ordersByUserID[userID][index], nil
}

func (s *OrderStore) orderIndex(userID, orderID string) (int, error) {
	for i, order := range s.ordersByUserID[userID] {
		if order.OrderID == orderID {
			return i, nil
		}
	}
	return 0, fmt.Errorf("order %q was not found for the selected user", orderID)
}
