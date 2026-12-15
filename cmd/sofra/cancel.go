package main

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"strings"
	"time"

	"sofra/internal/agent"
	"sofra/internal/config"
	"sofra/internal/tools"
	"sofra/internal/ui"
)

func cancelOrderQuestion(ctx context.Context, cfg config.Config, userID, question string, model *agent.OpenAI, input io.Reader, output io.Writer, encoder *ui.Encoder) error {
	selected, err := model.SelectCancellation(ctx, userID, question)
	if err != nil {
		response, failure := llmFailure(userID, "cancel_order", err)
		if err := encoder.Encode(output, response); err != nil {
			return err
		}
		return failure
	}
	if selected.Target == "clarify" || selected.Target == "refused" {
		message := "Please specify an order ID or explicitly request your latest order. No order was cancelled."
		if selected.Target == "refused" {
			message = "This cancellation request is not supported. No order was cancelled."
		}
		return encoder.Encode(output, ui.Response{Version: "1", Blocks: []ui.Block{ui.Text{Type: "text", Markdown: message}}, Audit: ui.Audit{UserID: userID, Intent: "cancel_order", Decision: selected.Target}})
	}
	started := time.Now()
	session, err := tools.LoadOrderSession(cfg.DataDir, userID, func() time.Time { return cfg.Now.Add(time.Since(started)) })
	if err != nil {
		return err
	}
	orderID := selected.OrderID
	if selected.Target == "latest" {
		orderID, err = session.LatestOrderID()
		if err != nil {
			return encoder.Encode(output, ui.Response{Version: "1", Blocks: []ui.Block{ui.Text{Type: "text", Markdown: err.Error()}}, Audit: ui.Audit{UserID: userID, Intent: "cancel_order", Decision: "clarify"}})
		}
	}
	return runCancellation(session, userID, orderID, input, output, encoder)
}

func runCancellation(session *tools.OrderSession, userID, orderID string, input io.Reader, output io.Writer, encoder *ui.Encoder) error {
	result, err := session.PrepareCancellation(orderID, 1)
	if encodeErr := encoder.Encode(output, cancellationUI(userID, result, err)); encodeErr != nil {
		return encodeErr
	}
	if err != nil || result.Confirmation == nil {
		return nil
	}
	scanner := bufio.NewScanner(input)
	turn := uint64(1)
	for scanner.Scan() {
		turn++
		line := strings.TrimSpace(scanner.Text())
		if line == "quit" {
			return nil
		}
		fields := strings.Fields(line)
		if len(fields) != 2 || fields[0] != "confirm" {
			response := ui.Response{Version: "1", Blocks: []ui.Block{ui.Text{Type: "text", Markdown: "Enter confirm followed by the displayed cancellation token, or quit. Changes to the target require a new request."}}, Audit: ui.Audit{UserID: userID, Intent: "cancel_order", Decision: "clarify"}}
			if err := encoder.Encode(output, response); err != nil {
				return err
			}
			continue
		}
		result, err = session.ConfirmCancellation(fields[1], orderID, turn)
		if encodeErr := encoder.Encode(output, cancellationUI(userID, result, err)); encodeErr != nil {
			return encodeErr
		}
	}
	return scanner.Err()
}

func cancellationUI(userID string, result tools.CancellationResult, err error) ui.Response {
	response := ui.Response{Version: "1", Audit: ui.Audit{UserID: userID, Intent: "cancel_order"}}
	switch {
	case err != nil:
		response.Audit.Decision = "refused"
		response.Blocks = []ui.Block{ui.Error{Type: "error", Code: "cancellation_unavailable", Message: err.Error()}}
	case result.Requirement != "":
		response.Audit.Decision = "blocked"
		response.Blocks = []ui.Block{ui.VerificationGate{Type: "verification_gate", Requirement: result.Requirement, Reason: "Only orders in received status can be cancelled. This order is " + result.Order.Status + ".", CTA: "Choose an order still in received status."}}
	case result.Confirmation != nil:
		response.Audit.Decision = "needs_confirmation"
		response.Blocks = []ui.Block{ui.ConfirmationPrompt{Type: "confirmation_prompt", Action: "cancel_order", Summary: fmt.Sprintf("Cancel order %s from %s (total %d TL)? Enter confirm %s on a separate line, or quit. This mock cancellation changes status only; it does not process a refund.", result.Order.OrderID, result.Order.Restaurant, result.Order.TotalTRY, result.Confirmation.Token), Params: map[string]any{"user_id": userID, "order_id": result.Order.OrderID, "total_try": result.Order.TotalTRY}, ConfirmToken: result.Confirmation.Token, ExpiresAt: result.Confirmation.ExpiresAt.Format(time.RFC3339Nano)}}
	case result.Cancelled:
		response.Audit.Decision = "answered"
		response.Blocks = []ui.Block{ui.OrderSummary{Type: "order_summary", OrderID: result.Order.OrderID, Restaurant: result.Order.Restaurant, TotalTRY: result.Order.TotalTRY, Status: result.Order.Status}}
	default:
		response.Audit.Decision = "refused"
		response.Blocks = []ui.Block{ui.Error{Type: "error", Code: "cancellation_unavailable", Message: "No cancellation result is available."}}
	}
	return response
}
