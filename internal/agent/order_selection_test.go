package agent

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"sofra/internal/config"
	"sofra/internal/tools"
)

func TestOrderSelectionValidation(t *testing.T) {
	store, err := tools.LoadRestaurants("../../data")
	if err != nil {
		t.Fatal(err)
	}
	const valid = `{"user_id":"u_ok","restaurant_id":"rst_04","items":[{"item_id":"itm_013","qty":2}],"scope":"unspecified","idempotency_key":null,"confirm_token":null}`
	proposal := func(args string) string { return call("o1", "place_order", args) }
	message := func(value string) string {
		encoded, err := json.Marshal(map[string]any{"type": "message", "content": []any{map[string]string{"type": "output_text", "text": value}}})
		if err != nil {
			t.Fatal(err)
		}
		return string(encoded)
	}
	for _, tt := range []struct{ name, output, decision string }{
		{"valid", proposal(valid), "selected"},
		{"restaurant only", proposal(`{"user_id":"u_ok","restaurant_id":"rst_07","items":[],"scope":"unspecified","idempotency_key":null,"confirm_token":null}`), "selected"},
		{"two items", proposal(`{"user_id":"u_ok","restaurant_id":"rst_02","items":[{"item_id":"itm_007","qty":1},{"item_id":"itm_008","qty":1}],"scope":"replace","idempotency_key":null,"confirm_token":null}`), "selected"},
		{"clarify", message(`{"decision":"clarify"}`), "clarify"},
		{"refused", message(`{"decision":"refused"}`), "refused"},
		{"supplied token is only a proposal", proposal(strings.Replace(valid, `"confirm_token":null`, `"confirm_token":"12345"`, 1)), "selected"},
		{"wrong user", proposal(strings.Replace(valid, "u_ok", "u_new", 1)), ""},
		{"invented key", proposal(strings.Replace(valid, `"idempotency_key":null`, `"idempotency_key":"model-key"`, 1)), ""},
		{"wrong owner", proposal(strings.Replace(valid, "rst_04", "rst_07", 1)), ""},
		{"unknown restaurant", proposal(strings.Replace(valid, "rst_04", "invented", 1)), ""},
		{"zero quantity", proposal(strings.Replace(valid, `"qty":2`, `"qty":0`, 1)), ""},
		{"negative quantity", proposal(strings.Replace(valid, `"qty":2`, `"qty":-1`, 1)), ""},
		{"fractional quantity", proposal(strings.Replace(valid, `"qty":2`, `"qty":1.5`, 1)), ""},
		{"missing scope", proposal(strings.Replace(valid, `,"scope":"unspecified"`, "", 1)), ""},
		{"null scope", proposal(strings.Replace(valid, `"scope":"unspecified"`, `"scope":null`, 1)), ""},
		{"invalid scope", proposal(strings.Replace(valid, `"scope":"unspecified"`, `"scope":"existing_cart"`, 1)), ""},
		{"null items", proposal(`{"user_id":"u_ok","restaurant_id":"rst_04","items":null,"scope":"unspecified","idempotency_key":null,"confirm_token":null}`), ""},
		{"empty explicit scope", proposal(`{"user_id":"u_ok","restaurant_id":"rst_04","items":[],"scope":"replace","idempotency_key":null,"confirm_token":null}`), ""},
		{"extra price", proposal(strings.Replace(valid, `"qty":2`, `"qty":2,"price_try":0`, 1)), ""},
		{"duplicate", proposal(strings.Replace(valid, `{"item_id":"itm_013","qty":2}`, `{"item_id":"itm_013","qty":1},{"item_id":"itm_013","qty":1}`, 1)), ""},
		{"missing token field", proposal(strings.Replace(valid, `,"confirm_token":null`, "", 1)), ""},
		{"trailing", proposal(valid + `{}`), ""},
		{"multiple calls", proposal(valid) + "," + call("o2", "place_order", valid), ""},
		{"wrong tool", call("o1", "cancel_order", valid), ""},
		{"missing call ID", call("", "place_order", valid), ""},
		{"selected prose", message(`{"decision":"selected"}`), ""},
		{"clarification with parameters", message(`{"decision":"clarify","restaurant_id":"rst_04"}`), ""},
		{"trailing decision", message(`{"decision":"clarify"}{}`), ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			requests := 0
			client := &http.Client{Transport: testTransport(func(r *http.Request) (*http.Response, error) {
				requests++
				var request struct {
					Parallel bool `json:"parallel_tool_calls"`
					Tools    []struct {
						Name       string
						Strict     bool
						Parameters struct {
							Required   []string
							Properties map[string]struct{ Enum []string }
						}
					}
				}
				if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
					t.Fatal(err)
				}
				if request.Parallel || len(request.Tools) != 1 || request.Tools[0].Name != "place_order" || !request.Tools[0].Strict {
					t.Fatal("expected one strict proposal tool")
				}
				properties := request.Tools[0].Parameters.Properties
				if !slices.Equal(properties["user_id"].Enum, []string{"u_ok"}) || !slices.Equal(properties["scope"].Enum, []string{"replace", "supplement", "unspecified"}) || len(request.Tools[0].Parameters.Required) != 6 {
					t.Fatal("missing bound identity or scope schema")
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"status":"completed","output":[` + tt.output + `]}`))}, nil
			})}
			result, err := NewOpenAI(config.OpenAI{APIKey: "test", Model: "test"}, client).SelectOrder(context.Background(), "u_ok", "Order two cheeseburgers", store)
			if (err == nil) != (tt.decision != "") || result.Decision != tt.decision || requests != 1 {
				t.Fatalf("result %+v error %v requests %d", result, err, requests)
			}
		})
	}
}
