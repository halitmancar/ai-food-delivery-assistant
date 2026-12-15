package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"time"

	"sofra/internal/agent"
	"sofra/internal/config"
	"sofra/internal/knowledge"
	"sofra/internal/tools"
	"sofra/internal/ui"
)

// runLLMQuestion routes the initial question and opens the appropriate
// trusted confirmation flow for a transaction.
func runLLMQuestion(ctx context.Context, cfg config.Config, userID, question string, client *http.Client, input io.Reader, output io.Writer, encoder *ui.Encoder) error {
	conversationCtx := ctx
	ctx, cancel := context.WithTimeout(ctx, 4*time.Minute)
	defer cancel()
	read, model, err := routeLLMQuestion(ctx, cfg, userID, question, client)
	if err != nil {
		response, failure := llmFailure(userID, "answer_question", err)
		if err := encoder.Encode(output, response); err != nil {
			return err
		}
		return failure
	}
	if read.Decision == "add_tip" {
		chat, err := newConversation(cfg, userID, client)
		if err != nil {
			return err
		}
		chat.turn = 1
		response, err := chat.prepareTip(ctx, question)
		if encodeErr := encoder.Encode(output, response); encodeErr != nil {
			return encodeErr
		}
		if err != nil || chat.pendingAction == "" {
			return err
		}
		return chat.run(conversationCtx, "", input, output, encoder)
	}
	if read.Decision == "cancel_order" {
		return cancelOrderQuestion(ctx, cfg, userID, question, model, input, output, encoder)
	}
	if read.Decision == "order_items" {
		return orderNamedItems(conversationCtx, cfg, userID, question, model, input, output, encoder)
	}
	if read.Decision == "order_cart" {
		chat, err := newConversation(cfg, userID, client)
		if err != nil {
			return err
		}
		chat.turn = 1
		result, prepareErr := chat.session.PrepareCart(chat.turn)
		response := chat.orderConfirmationResponse(result, prepareErr, "")
		if err := encoder.Encode(output, response); err != nil {
			return err
		}
		if chat.pendingAction == "" {
			return nil
		}
		return chat.run(conversationCtx, "", input, output, encoder)
	}
	response, err := llmReadResponse(ctx, cfg, userID, question, model, read)
	if encodeErr := encoder.Encode(output, response); encodeErr != nil {
		return encodeErr
	}
	return err
}

func routeLLMQuestion(ctx context.Context, cfg config.Config, userID, question string, client *http.Client) (agent.ReadResult, *agent.OpenAI, error) {
	openAIConfig, err := config.LoadOpenAI()
	if err != nil {
		return agent.ReadResult{}, nil, err
	}
	model := agent.NewOpenAI(openAIConfig, client)
	read, err := llmRead(ctx, cfg.DataDir, userID, question, model)
	return read, model, err
}

func llmReadResponse(ctx context.Context, cfg config.Config, userID, question string, model *agent.OpenAI, read agent.ReadResult) (ui.Response, error) {
	var message, intent string
	switch read.Decision {
	case "user_details":
		if read.User == nil || read.User.ID != userID {
			return llmFailure(userID, "get_user", fmt.Errorf("missing or mismatched user details"))
		}
		user := read.User
		message := fmt.Sprintf("Wallet balance: %d TL. Saved card: %t. Age verified: %t. Address: %s. District: %s.", user.WalletBalanceTRY, user.PaymentMethod, user.AgeVerified, user.Address, user.District)
		return ui.Response{Version: "1", Blocks: []ui.Block{ui.Text{Type: "text", Markdown: message}}, Audit: ui.Audit{UserID: userID, Intent: "get_user", Decision: "answered"}}, nil
	case "tip_list":
		return tipHistoryUI(userID, read.TipPayments), nil
	case "order_clarify":
		read.Decision = "clarify"
		intent, message = "place_order", "Please specify the restaurant, items and quantities to order, and whether they replace or supplement your cart. Address and payment-rule changes are not supported. No order was placed."
	case "order_list":
		blocks := make([]ui.Block, 0, len(read.Orders))
		for _, order := range read.Orders {
			blocks = append(blocks, ui.OrderSummary{Type: "order_summary", OrderID: order.OrderID, Restaurant: order.Restaurant, TotalTRY: order.TotalTRY, Status: order.Status})
		}
		if len(blocks) == 0 {
			blocks = append(blocks, ui.Text{Type: "text", Markdown: "You have no orders."})
		}
		return ui.Response{Version: "1", Blocks: blocks, Audit: ui.Audit{UserID: userID, Intent: "list_orders", Decision: "answered"}}, nil
	case "restaurant_menu":
		blocks := []ui.Block{ui.Text{Type: "text", Markdown: "Menu for " + read.RestaurantName}}
		for _, item := range read.Menu {
			blocks = append(blocks, ui.MenuItem{Type: "menu_item", ItemID: item.ItemID, Name: item.Name, PriceTRY: item.PriceTRY, Available: item.Available, AgeRestricted: item.AgeRestricted, Category: item.Category})
		}
		if len(read.Menu) == 0 {
			blocks = append(blocks, ui.Text{Type: "text", Markdown: "This restaurant has no menu items listed."})
		}
		return ui.Response{Version: "1", Blocks: blocks, Audit: ui.Audit{UserID: userID, Intent: "get_menu", Decision: "answered"}}, nil
	case "menu_clarify":
		read.Decision = "clarify"
		intent, message = "get_menu", "Please specify one restaurant by its name or ID so I can show its menu."
	case "restaurant_search":
		blocks := make([]ui.Block, 0, len(read.Restaurants))
		for _, restaurant := range read.Restaurants {
			blocks = append(blocks, ui.RestaurantCard{Type: "restaurant_card", RestaurantID: restaurant.ID, Name: restaurant.Name, Cuisine: restaurant.Cuisine, Rating: restaurant.Rating, District: restaurant.District, DeliveryFeeTRY: restaurant.DeliveryFeeTRY, MinOrderTRY: restaurant.MinOrderTRY, ETAMin: restaurant.ETAMin})
		}
		if len(blocks) == 0 {
			blocks = append(blocks, ui.Text{Type: "text", Markdown: "No restaurants match these filters for the requested delivery district."})
		}
		return ui.Response{Version: "1", Blocks: blocks, Audit: ui.Audit{UserID: userID, Intent: "search_restaurants", Decision: "answered"}}, nil
	case "knowledge":
		index, err := knowledge.Load(cfg.DataDir, cfg.Now)
		if err != nil {
			return llmFailure(userID, "knowledge_question", err)
		}
		answer, err := model.AnswerKnowledge(ctx, question, index)
		if err != nil {
			return llmFailure(userID, "knowledge_question", err)
		}
		return ui.Response{Version: "1", Blocks: []ui.Block{ui.Text{Type: "text", Markdown: answer.Answer}},
			Audit: ui.Audit{UserID: userID, Intent: "knowledge_question", Decision: answer.Decision, KBDocIDs: answer.KBDocIDs}}, nil
	case "search_clarify":
		read.Decision = "clarify"
		intent, message = "search_restaurants", "Please clarify which food, restaurant, or cuisine you mean; the search has more than one plausible interpretation."
	case "clarify":
		intent, message = "clarify_request", "Please clarify your request. This version supports ordering, cancellation and tips with separate confirmation, order and tip history, cart reads, named restaurant menus, policy questions, and restaurant searches by name, food, cuisine, or delivery district."
	case "refused":
		intent, message = "unsupported_request", "This version supports ordering, cancellation and tips with separate confirmation, order and tip history, cart reads, named restaurant menus, restaurant searches, and separate policy questions. It cannot perform the requested action, other lookup, or combined request. No changes were made."
	case "answered":
		if len(read.Cart.Items) == 0 {
			return cartResult(userID, ui.Text{Type: "text", Markdown: "Your cart is empty."}, nil)
		}
		block, err := populatedCartBlock(read.Cart, read.Menu, *read.Quote, read.RestaurantName, read.RestaurantETAMin)
		return cartResult(userID, block, err)
	default:
		return llmFailure(userID, "answer_question", fmt.Errorf("unexpected routing decision"))
	}
	return ui.Response{
		Version: "1",
		Blocks:  []ui.Block{ui.Text{Type: "text", Markdown: message}},
		Audit:   ui.Audit{UserID: userID, Intent: intent, Decision: read.Decision},
	}, nil
}

func llmFailure(userID, intent string, err error) (ui.Response, error) {
	return ui.Response{Version: "1",
		Blocks: []ui.Block{ui.Error{Type: "error", Code: "answer_unavailable", Message: "Unable to answer this question. Check the application data and model connection."}},
		Audit:  ui.Audit{UserID: userID, Intent: intent, Decision: "refused"}}, err
}

func llmRead(ctx context.Context, dataDir, userID, question string, model *agent.OpenAI) (agent.ReadResult, error) {
	userStore, err := tools.LoadUsers(dataDir)
	if err != nil {
		return agent.ReadResult{}, err
	}
	user, err := userStore.GetUser(userID)
	if err != nil {
		return agent.ReadResult{}, err
	}
	cartStore, err := tools.LoadCarts(dataDir)
	if err != nil {
		return agent.ReadResult{}, err
	}
	restaurantStore, err := tools.LoadRestaurants(dataDir)
	if err != nil {
		return agent.ReadResult{}, err
	}
	orderStore, err := tools.LoadOrders(dataDir)
	if err != nil {
		return agent.ReadResult{}, err
	}
	return model.ReadQuestion(ctx, userID, user.District, question, cartStore, restaurantStore, tools.NewCheckout(userStore, restaurantStore), orderStore, userStore)
}
