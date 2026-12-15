package main

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"sofra/internal/agent"
	"sofra/internal/config"
	"sofra/internal/tools"
	"sofra/internal/ui"
)

// conversation keeps transaction state and pending user choices across questions.
// It does not send accumulated conversation text or tokens back to the model.
type conversation struct {
	cfg            config.Config
	userID         string
	model          *agent.OpenAI
	session        *tools.OrderSession
	now            func() time.Time
	turn           uint64
	pendingAction  string
	pendingOrderID string
	pendingTipTRY  int64
	scopeChoice    *agent.OrderSelection
	orderDraft     *agent.OrderSelection
	lastOrderToken string
}

func newConversation(cfg config.Config, userID string, client *http.Client) (*conversation, error) {
	modelConfig, err := config.LoadOpenAI()
	if err != nil {
		return nil, err
	}
	started := time.Now()
	now := func() time.Time { return cfg.Now.Add(time.Since(started)) }
	session, err := tools.LoadOrderSession(cfg.DataDir, userID, now)
	if err != nil {
		return nil, err
	}
	return &conversation{cfg: cfg, userID: userID, model: agent.NewOpenAI(modelConfig, client), session: session, now: now}, nil
}

func runChat(ctx context.Context, cfg config.Config, userID, initial string, client *http.Client, input io.Reader, output io.Writer, encoder *ui.Encoder) error {
	chat, err := newConversation(cfg, userID, client)
	if err != nil {
		return err
	}
	return chat.run(ctx, initial, input, output, encoder)
}

func (chat *conversation) run(ctx context.Context, initial string, input io.Reader, output io.Writer, encoder *ui.Encoder) error {
	answer := func(question string) error {
		response, err := chat.respond(ctx, question)
		if encodeErr := encoder.Encode(output, response); encodeErr != nil {
			return encodeErr
		}
		return err
	}
	if initial != "" {
		if err := answer(initial); err != nil {
			return err
		}
	}
	scanner := bufio.NewScanner(input)
	for scanner.Scan() {
		question := strings.TrimSpace(scanner.Text())
		if question == "quit" {
			return nil
		}
		if question == "" {
			continue
		}
		if err := answer(question); err != nil {
			return err
		}
	}
	return scanner.Err()
}

func (c *conversation) clarify(message string) ui.Response {
	return ui.Response{Version: "1", Blocks: []ui.Block{ui.Text{Type: "text", Markdown: message}}, Audit: ui.Audit{UserID: c.userID, Intent: "clarify_request", Decision: "clarify"}}
}

func (c *conversation) respond(ctx context.Context, question string) (ui.Response, error) {
	c.turn++
	fields := strings.Fields(question)
	if len(fields) > 0 && strings.EqualFold(strings.TrimRight(fields[0], ",:"), "confirm") {
		if len(fields) > 2 && (c.orderDraft != nil || c.scopeChoice != nil) {
			return c.reviseOrder(ctx, question)
		}
		if len(fields) == 2 && c.pendingAction == "" && fields[1] == c.lastOrderToken {
			result, err := c.session.ConfirmCart(fields[1], c.turn)
			return c.orderConfirmationResponse(result, err, ""), nil
		}
		if len(fields) != 2 || c.pendingAction == "" {
			return ui.Response{Version: "1", Blocks: []ui.Block{ui.Error{Type: "error", Code: "invalid_confirmation", Message: "Use confirm followed by the code from a pending proposal. No action was executed."}}, Audit: ui.Audit{UserID: c.userID, Intent: "confirm_action", Decision: "refused"}}, nil
		}
		switch c.pendingAction {
		case "add_tip":
			result, err := c.session.ConfirmTip(fields[1], c.pendingOrderID, c.pendingTipTRY, c.turn)
			if result.Confirmation == nil {
				c.clearPending()
			}
			return tipUI(c.userID, result, err), nil
		case "place_order":
			result, err := c.session.ConfirmCart(fields[1], c.turn)
			return c.orderConfirmationResponse(result, err, fields[1]), nil
		case "cancel_order":
			result, err := c.session.ConfirmCancellation(fields[1], c.pendingOrderID, c.turn)
			if result.Confirmation == nil {
				c.pendingAction = ""
			}
			return cancellationUI(c.userID, result, err), nil
		}
	}
	if question == "replace" || question == "supplement" {
		if c.scopeChoice == nil {
			return c.clarify("There is no pending replace-or-supplement question."), nil
		}
		selected := *c.scopeChoice
		return c.prepareSelection(selected, question), nil
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Minute)
	defer cancel()
	snapshot := c.session.ReadSnapshot()
	user, err := snapshot.UserStore.GetUser(c.userID)
	if err != nil {
		return llmFailure(c.userID, "answer_question", err)
	}
	read, err := c.model.ReadQuestion(ctx, c.userID, user.District, question, snapshot.CartStore, snapshot.RestaurantStore, tools.NewCheckout(snapshot.UserStore, snapshot.RestaurantStore), snapshot.OrderStore, snapshot.UserStore)
	if err != nil {
		return llmFailure(c.userID, "answer_question", err)
	}
	switch read.Decision {
	case "tip_list":
		read.TipPayments = c.session.TipPayments()
	case "add_tip":
		return c.prepareTip(ctx, question)
	case "order_cart":
		c.clearPending()
		result, err := c.session.PrepareCart(c.turn)
		return c.orderConfirmationResponse(result, err, ""), nil
	case "order_items":
		c.clearPending()
		selected, err := c.model.SelectOrder(ctx, c.userID, question, snapshot.RestaurantStore)
		if err != nil {
			return llmFailure(c.userID, "place_order", err)
		}
		if selected.Decision != "selected" {
			response := c.clarify("Specify one restaurant and exact menu items and quantities. No order was placed.")
			response.Audit.Intent = "place_order"
			response.Audit.Decision = selected.Decision
			return response, nil
		}
		return c.prepareSelection(selected, selected.Scope), nil
	case "cancel_order":
		c.clearPending()
		selected, err := c.model.SelectCancellation(ctx, c.userID, question)
		if err != nil {
			return llmFailure(c.userID, "cancel_order", err)
		}
		if selected.Target == "clarify" || selected.Target == "refused" {
			response := c.clarify("Specify an order ID or your latest order. No order was cancelled.")
			response.Audit.Intent = "cancel_order"
			response.Audit.Decision = selected.Target
			return response, nil
		}
		orderID := selected.OrderID
		if selected.Target == "latest" {
			orderID, err = c.session.LatestOrderID()
			if err != nil {
				return c.clarify(err.Error()), nil
			}
		}
		result, err := c.session.PrepareCancellation(orderID, c.turn)
		if result.Confirmation != nil {
			c.pendingAction = "cancel_order"
			c.pendingOrderID = orderID
		}
		return cancellationUI(c.userID, result, err), nil
	case "order_clarify":
		c.clearPending()
	}
	cfg := c.cfg
	cfg.Now = c.now()
	return llmReadResponse(ctx, cfg, c.userID, question, c.model, read)
}

func (c *conversation) clearPending() {
	c.pendingAction = ""
	c.pendingOrderID = ""
	c.pendingTipTRY = 0
	c.scopeChoice = nil
	c.orderDraft = nil
}

func (c *conversation) prepareSelection(selected agent.OrderSelection, scope string) ui.Response {
	result, err := c.session.PrepareSelection(selected.RestaurantID, selected.Items, scope, c.turn)
	if errors.Is(err, tools.ErrOrderScope) {
		c.scopeChoice = &selected
		return orderScopeResponse(c.userID, err)
	}
	c.scopeChoice = nil
	if result.Confirmation != nil {
		c.pendingAction = "place_order"
		selected.Scope = result.Scope
		c.orderDraft = &selected
	} else {
		c.pendingAction = ""
		c.orderDraft = nil
	}
	return orderResultUI(c.userID, result, err)
}

func (c *conversation) orderConfirmationResponse(result tools.OrderResult, err error, token string) ui.Response {
	if result.Order != nil {
		c.lastOrderToken = token
		c.clearPending()
	} else if result.Confirmation != nil {
		c.pendingAction = "place_order"
		if c.orderDraft == nil {
			c.orderDraft = &agent.OrderSelection{Decision: "selected", RestaurantID: *result.Cart.RestaurantID, Items: result.Cart.Items, Scope: "replace"}
		}
	} else {
		c.clearPending()
	}
	return orderResultUI(c.userID, result, err)
}

func (c *conversation) reviseOrder(ctx context.Context, question string) (ui.Response, error) {
	previous := c.orderDraft
	if previous == nil {
		previous = c.scopeChoice
	}
	c.session.DiscardOrderApprovals()
	c.clearPending()
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	selected, err := c.model.ReviseOrder(ctx, c.userID, question, *previous, c.session.ReadSnapshot().RestaurantStore)
	if err != nil {
		return llmFailure(c.userID, "place_order", err)
	}
	if selected.Decision != "selected" {
		response := c.clarify("The previous approval was revoked. Specify the restaurant, items and quantities for a new proposal.")
		response.Audit.Intent = "place_order"
		response.Audit.Decision = selected.Decision
		return response, nil
	}
	return c.prepareSelection(selected, selected.Scope), nil
}
