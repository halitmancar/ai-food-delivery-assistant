package main

import (
	"context"
	"fmt"
	"time"

	"sofra/internal/tools"
	"sofra/internal/ui"
)

func (c *conversation) prepareTip(ctx context.Context, question string) (ui.Response, error) {
	c.clearPending()
	selected, err := c.model.SelectTip(ctx, c.userID, question)
	if err != nil {
		return llmFailure(c.userID, "add_tip", err)
	}
	if selected.Target == "clarify" || selected.Target == "refused" {
		message := "Specify an order ID or your latest order and a whole-TL tip amount. Tips are additional payments, not edits. No tip was charged."
		if selected.Target == "refused" {
			message = "This tip request is not supported. No tip was charged."
		}
		return ui.Response{Version: "1", Blocks: []ui.Block{ui.Text{Type: "text", Markdown: message}}, Audit: ui.Audit{UserID: c.userID, Intent: "add_tip", Decision: selected.Target}}, nil
	}
	orderID := selected.OrderID
	if selected.Target == "latest" {
		orderID, err = c.session.LatestOrderID()
		if err != nil {
			response := c.clarify(err.Error())
			response.Audit.Intent = "add_tip"
			return response, nil
		}
	}
	result, err := c.session.PrepareTip(orderID, *selected.AmountTRY, c.turn)
	if result.Confirmation != nil {
		c.pendingAction = "add_tip"
		c.pendingOrderID = orderID
		c.pendingTipTRY = *selected.AmountTRY
	}
	return tipUI(c.userID, result, err), nil
}

func tipUI(userID string, result tools.TipResult, err error) ui.Response {
	response := ui.Response{Version: "1", Audit: ui.Audit{UserID: userID, Intent: "add_tip"}}
	eligibility := result.Eligibility
	switch {
	case err != nil:
		response.Audit.Decision = "refused"
		response.Blocks = []ui.Block{ui.Error{Type: "error", Code: "tip_unavailable", Message: err.Error()}}
	case eligibility.Requirement != "":
		response.Audit.Decision = "blocked"
		reason, cta := "This order is cancelled or its seven-day tipping window has expired.", "Choose an eligible order."
		if eligibility.Requirement == "sufficient_funds" {
			reason, cta = "The wallet cannot cover this tip and there is no saved card.", "Top up the wallet or add a payment method."
		}
		response.Blocks = []ui.Block{ui.VerificationGate{Type: "verification_gate", Requirement: eligibility.Requirement, Reason: reason, CTA: cta}}
	case result.Confirmation != nil:
		response.Audit.Decision = "needs_confirmation"
		response.Blocks = []ui.Block{ui.ConfirmationPrompt{Type: "confirmation_prompt", Action: "add_tip", Summary: fmt.Sprintf("Add a %d TL tip to order %s from %s? Wallet: %d TL; saved card: %d TL. This is an additional mock payment, not an edit of earlier tips. Enter confirm %s on a separate line, or quit.", eligibility.AmountTRY, eligibility.Order.OrderID, eligibility.Order.Restaurant, eligibility.WalletTRY, eligibility.CardTRY, result.Confirmation.Token), Params: map[string]any{"user_id": userID, "order_id": eligibility.Order.OrderID, "amount_try": eligibility.AmountTRY, "wallet_try": eligibility.WalletTRY, "card_try": eligibility.CardTRY}, ConfirmToken: result.Confirmation.Token, ExpiresAt: result.Confirmation.ExpiresAt.Format(time.RFC3339Nano)}}
	case result.Payment != nil:
		payment := result.Payment
		response.Audit.Decision = "answered"
		response.Blocks = []ui.Block{ui.Text{Type: "text", Markdown: fmt.Sprintf("Recorded an additional %d TL mock tip for order %s. Wallet charged: %d TL; mock card charged: %d TL. Payment ID: %s.", payment.AmountTRY, payment.OrderID, payment.WalletTRY, payment.CardTRY, payment.ID)}}
	default:
		response.Audit.Decision = "refused"
		response.Blocks = []ui.Block{ui.Error{Type: "error", Code: "tip_unavailable", Message: "No tip result is available."}}
	}
	return response
}

// Payments come from the selected user's session, never model-authored amounts.
func tipHistoryUI(userID string, payments []tools.TipPayment) ui.Response {
	blocks := make([]ui.Block, 0, len(payments))
	for i := len(payments) - 1; i >= 0; i-- {
		payment := payments[i]
		blocks = append(blocks, ui.Text{Type: "text", Markdown: fmt.Sprintf("Mock tip: %d TL for order %s. Wallet: %d TL; card: %d TL. Recorded: %s. Payment ID: %s.", payment.AmountTRY, payment.OrderID, payment.WalletTRY, payment.CardTRY, payment.CreatedAt.Format(time.RFC3339Nano), payment.ID)})
	}
	if len(blocks) == 0 {
		blocks = append(blocks, ui.Text{Type: "text", Markdown: "You have no confirmed tips in this session. Tip history resets when the application exits."})
	}
	return ui.Response{Version: "1", Blocks: blocks, Audit: ui.Audit{UserID: userID, Intent: "list_tips", Decision: "answered"}}
}
