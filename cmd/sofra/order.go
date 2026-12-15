package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"sofra/internal/config"
	"sofra/internal/tools"
	"sofra/internal/ui"
)

// orderCart runs the shared trusted flow for explicit CLI and model-routed
// existing-cart requests. Only an exact confirm command can reach execution.
func orderCart(cfg config.Config, userID string, input io.Reader, output io.Writer, encoder *ui.Encoder) error {
	started := time.Now()
	// Advance the configured simulation clock by elapsed monotonic time, not wall date.
	session, err := tools.LoadOrderSession(cfg.DataDir, userID, func() time.Time { return cfg.Now.Add(time.Since(started)) })
	if err != nil {
		return err
	}
	return runOrderSession(session, userID, input, output, encoder)
}

func runOrderSession(session *tools.OrderSession, userID string, input io.Reader, output io.Writer, encoder *ui.Encoder) error {
	result, err := session.PrepareCart(1)
	return continueOrderSession(session, userID, bufio.NewScanner(input), output, encoder, 1, result, err)
}

func continueOrderSession(session *tools.OrderSession, userID string, scanner *bufio.Scanner, output io.Writer, encoder *ui.Encoder, turn uint64, result tools.OrderResult, err error) error {
	if err := encoder.Encode(output, orderResultUI(userID, result, err)); err != nil {
		return err
	}
	if err != nil || result.Confirmation == nil {
		return nil
	}
	for scanner.Scan() {
		turn++
		line := strings.TrimSpace(scanner.Text())
		if line == "quit" {
			return nil
		}
		fields := strings.Fields(line)
		if len(fields) != 2 || fields[0] != "confirm" {
			response := ui.Response{Version: "1", Blocks: []ui.Block{ui.Text{Type: "text", Markdown: "To approve the displayed order, enter confirm followed by its token. Enter quit to leave without ordering."}}, Audit: ui.Audit{UserID: userID, Intent: "place_order", Decision: "clarify"}}
			if err := encoder.Encode(output, response); err != nil {
				return err
			}
			continue
		}
		result, err = session.ConfirmCart(fields[1], turn)
		if err := encoder.Encode(output, orderResultUI(userID, result, err)); err != nil {
			return err
		}
	}
	return scanner.Err()
}

func orderResultUI(userID string, result tools.OrderResult, err error) ui.Response {
	response := ui.Response{Version: "1", Audit: ui.Audit{UserID: userID, Intent: "place_order"}}
	if errors.Is(err, tools.ErrOrderItems) {
		response.Audit.Decision = "clarify"
		response.Blocks = []ui.Block{ui.Text{Type: "text", Markdown: err.Error() + ". No order was placed."}}
		return response
	}
	if err != nil {
		response.Audit.Decision = "refused"
		response.Blocks = []ui.Block{ui.Error{Type: "error", Code: "order_unavailable", Message: err.Error()}}
		return response
	}
	if requirement := result.Eligibility.Requirement; requirement != "" {
		messages := map[string][2]string{
			"out_of_service_area": {"The restaurant does not deliver to your district.", "Choose a restaurant that delivers to your district."},
			"item_unavailable":    {"A selected item is missing or unavailable.", "Choose available menu items."},
			"age_18_plus":         {"A selected item requires age verification.", "Complete age verification."},
			"min_order":           {"The subtotal does not meet the restaurant minimum.", "Add items to meet the minimum."},
			"sufficient_funds":    {"Your wallet cannot cover the total and no saved card is available.", "Add funds or a payment method."},
		}
		message := messages[requirement]
		response.Audit.Decision = "blocked"
		response.Blocks = []ui.Block{ui.VerificationGate{Type: "verification_gate", Requirement: requirement, Reason: message[0], CTA: message[1]}}
		return response
	}
	if result.Confirmation != nil {
		eligibility := result.Eligibility
		itemNames := make(map[string]string, len(result.Menu))
		for _, item := range result.Menu {
			itemNames[item.ItemID] = item.Name
		}
		itemDescriptions := make([]string, 0, len(result.Cart.Items))
		for _, item := range result.Cart.Items {
			itemDescriptions = append(itemDescriptions, fmt.Sprintf("%d × %s", item.Qty, itemNames[item.ItemID]))
		}
		scopeSummary := "Order the existing cart unchanged."
		if result.Scope == "replace" {
			scopeSummary = "Order only the requested items, replacing the existing cart."
		}
		if result.Scope == "supplement" {
			scopeSummary = "Add the requested items to the existing cart and order both."
		}
		response.Audit.Decision = "needs_confirmation"
		response.Blocks = []ui.Block{ui.ConfirmationPrompt{
			Type:    "confirmation_prompt",
			Action:  "place_order",
			Summary: strings.Join(itemDescriptions, "; ") + ". " + scopeSummary + " " + fmt.Sprintf("Order the displayed selection from %s for %d TL (%d TL wallet, %d TL saved card). Enter confirm %s on the next turn to approve, or quit.", result.RestaurantName, eligibility.Quote.TotalTRY, eligibility.WalletTRY, eligibility.CardTRY, result.Confirmation.Token),
			Params: map[string]any{
				"scope":         result.Scope,
				"user_id":       userID,
				"restaurant_id": *result.Cart.RestaurantID,
				"items":         result.Cart.Items,
				"address":       result.Address,
				"total_try":     eligibility.Quote.TotalTRY,
				"wallet_try":    eligibility.WalletTRY,
				"card_try":      eligibility.CardTRY,
			},
			ConfirmToken: result.Confirmation.Token,
			ExpiresAt:    result.Confirmation.ExpiresAt.Format(time.RFC3339Nano),
		}}
		return response
	}
	response.Audit.Decision = "answered"
	order := result.Order
	response.Blocks = []ui.Block{ui.OrderSummary{Type: "order_summary", OrderID: order.OrderID, Restaurant: order.Restaurant, TotalTRY: order.TotalTRY, Status: order.Status}}
	return response
}
