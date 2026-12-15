package agent

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"sofra/internal/tools"
)

// The named-selection adapter adds scope; the transaction fields stay intact.
const placeOrderTool = `{"type":"function","name":"place_order","description":"Propose ordering the selected user's existing cart unchanged. Go checks gates and requires a separate confirmation turn. Never executes from this routing call. Pass null for idempotency_key and confirm_token; Go owns approvals and derives keys.","strict":true,
  "parameters":{"type":"object","properties":{"user_id":{"type":"string"},"restaurant_id":{"type":"string"},"items":{"type":"array","items":{"type":"object","properties":{"item_id":{"type":"string"},"qty":{"type":"integer"}},"required":["item_id","qty"],"additionalProperties":false}},"idempotency_key":{"type":["string","null"]},"confirm_token":{"type":["string","null"]}},"required":["user_id","restaurant_id","items","idempotency_key","confirm_token"],"additionalProperties":false}}`

type placeOrderArguments struct {
	UserID         string           `json:"user_id"`
	RestaurantID   string           `json:"restaurant_id"`
	Items          []tools.CartItem `json:"items"`
	IdempotencyKey *string          `json:"idempotency_key"`
	ConfirmToken   *string          `json:"confirm_token"`
	Scope          *string          `json:"scope"`
}

func namedOrderTool(userID string) (json.RawMessage, error) {
	var definition map[string]any
	if err := json.Unmarshal([]byte(placeOrderTool), &definition); err != nil {
		return nil, fmt.Errorf("decode place_order schema: %w", err)
	}
	definition["description"] = "Propose the named restaurant and menu items. Scope records an explicit replace/supplement choice, otherwise unspecified. Go checks gates and requires separate confirmation. Set idempotency_key and confirm_token to null."
	parameters := definition["parameters"].(map[string]any)
	properties := parameters["properties"].(map[string]any)
	properties["user_id"].(map[string]any)["enum"] = []string{userID}
	properties["scope"] = map[string]any{"type": "string", "enum": []string{"replace", "supplement", "unspecified"}}
	parameters["required"] = append(parameters["required"].([]any), "scope")
	data, err := json.Marshal([]any{definition})
	if err != nil {
		return nil, fmt.Errorf("encode named place_order schema: %w", err)
	}
	return data, nil
}

// decodePlaceOrderArguments validates the shared proposal contract. A supplied
// token is data only; neither proposal adapter may consume it or execute an order.
func decodePlaceOrderArguments(arguments, userID string) (placeOrderArguments, error) {
	var args placeOrderArguments
	decoder := json.NewDecoder(strings.NewReader(arguments))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&args); err != nil {
		return placeOrderArguments{}, fmt.Errorf("decode place_order arguments: %w", err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal([]byte(arguments), &fields); err != nil {
		return placeOrderArguments{}, fmt.Errorf("decode place_order fields: %w", err)
	}
	for _, field := range []string{"user_id", "restaurant_id", "items", "idempotency_key", "confirm_token"} {
		if fields[field] == nil {
			return placeOrderArguments{}, fmt.Errorf("missing place_order argument: %s", field)
		}
	}
	if args.UserID != userID {
		return placeOrderArguments{}, fmt.Errorf("place_order user mismatch")
	}
	if args.IdempotencyKey != nil {
		return placeOrderArguments{}, fmt.Errorf("place_order idempotency key must be derived by Go")
	}
	if fields["scope"] != nil && args.Scope == nil {
		return placeOrderArguments{}, fmt.Errorf("place_order scope cannot be null")
	}
	return args, nil
}

// validateCartOrderCall limits the router's proposal to the unchanged current cart.
func validateCartOrderCall(arguments, userID string, cartStore *tools.CartStore) error {
	args, err := decodePlaceOrderArguments(arguments, userID)
	if err != nil {
		return err
	}
	if args.Scope != nil || cartStore == nil {
		return fmt.Errorf("unexpected cart order scope or missing cart store")
	}
	cart, err := cartStore.GetCart(userID)
	if err != nil {
		return err
	}
	if cart.RestaurantID == nil || len(cart.Items) == 0 || args.RestaurantID != *cart.RestaurantID || !slices.Equal(args.Items, cart.Items) {
		return fmt.Errorf("place_order arguments must match the existing cart unchanged")
	}
	return nil
}
