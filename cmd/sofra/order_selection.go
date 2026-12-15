package main

import (
	"context"
	"io"
	"time"

	"sofra/internal/agent"
	"sofra/internal/config"
	"sofra/internal/tools"
	"sofra/internal/ui"
)

func orderNamedItems(ctx context.Context, cfg config.Config, userID, question string, model *agent.OpenAI, input io.Reader, output io.Writer, encoder *ui.Encoder) error {
	restaurantStore, err := tools.LoadRestaurants(cfg.DataDir)
	if err != nil {
		return err
	}
	selection, err := model.SelectOrder(ctx, userID, question, restaurantStore)
	if err != nil {
		response, failure := llmFailure(userID, "place_order", err)
		if err := encoder.Encode(output, response); err != nil {
			return err
		}
		return failure
	}
	if selection.Decision != "selected" {
		message := "Please specify one restaurant and exact menu items and quantities. No order was placed."
		if selection.Decision == "refused" {
			message = "This order request is not supported. No order was placed."
		}
		return encoder.Encode(output, ui.Response{Version: "1", Blocks: []ui.Block{ui.Text{Type: "text", Markdown: message}}, Audit: ui.Audit{UserID: userID, Intent: "place_order", Decision: selection.Decision}})
	}
	started := time.Now()
	now := func() time.Time { return cfg.Now.Add(time.Since(started)) }
	session, err := tools.LoadOrderSession(cfg.DataDir, userID, now)
	if err != nil {
		return err
	}
	chat := &conversation{cfg: cfg, userID: userID, model: model, session: session, now: now, turn: 1}
	return runNamedOrderSession(ctx, chat, selection, input, output, encoder)
}

func runNamedOrderSession(ctx context.Context, chat *conversation, selection agent.OrderSelection, input io.Reader, output io.Writer, encoder *ui.Encoder) error {
	response := chat.prepareSelection(selection, selection.Scope)
	if err := encoder.Encode(output, response); err != nil {
		return err
	}
	if chat.pendingAction == "" && chat.scopeChoice == nil {
		return nil
	}
	return chat.run(ctx, "", input, output, encoder)
}

// Both CLI entry paths explain the scope choice before asking for confirmation.
func orderScopeResponse(userID string, err error) ui.Response {
	return ui.Response{Version: "1", Blocks: []ui.Block{ui.Text{Type: "text", Markdown: err.Error() + ". Enter replace to order only the requested items, or supplement to add them to the existing cart (same restaurant only). You can also enter quit. No order has been placed."}}, Audit: ui.Audit{UserID: userID, Intent: "place_order", Decision: "clarify"}}
}
