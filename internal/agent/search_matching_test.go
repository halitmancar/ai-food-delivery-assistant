package agent

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"sofra/internal/config"
	"sofra/internal/tools"
)

func TestSearchSelectionValidation(t *testing.T) {
	store, err := tools.LoadRestaurants("../../data")
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name, output     string
		wantErr, clarify bool
		count            int
	}{
		{"food", `{"decision":"matched","matches":[{"restaurant_id":"rst_03","item_id":"itm_011"}]}`, false, false, 1},
		{"restaurant", `{"decision":"matched","matches":[{"restaurant_id":"rst_03","item_id":null}]}`, false, false, 1},
		{"deduplicate restaurant", `{"decision":"matched","matches":[{"restaurant_id":"rst_03","item_id":"itm_011"},{"restaurant_id":"rst_03","item_id":"itm_009"}]}`, false, false, 1},
		{"empty", `{"decision":"matched","matches":[]}`, false, false, 0},
		{"ambiguous", `{"decision":"clarify","matches":[]}`, false, true, 0},
		{"other cuisine remains eligible", `{"decision":"matched","matches":[{"restaurant_id":"rst_08","item_id":"itm_027"}]}`, false, false, 1},
		{"out of district", `{"decision":"matched","matches":[{"restaurant_id":"rst_02","item_id":null}]}`, true, false, 0},
		{"wrong item owner", `{"decision":"matched","matches":[{"restaurant_id":"rst_03","item_id":"itm_027"}]}`, true, false, 0},
		{"invented item", `{"decision":"matched","matches":[{"restaurant_id":"rst_03","item_id":"fake"}]}`, true, false, 0},
		{"missing item", `{"decision":"matched","matches":[{"restaurant_id":"rst_03"}]}`, true, false, 0},
		{"missing matches", `{"decision":"matched"}`, true, false, 0},
		{"null matches", `{"decision":"matched","matches":null}`, true, false, 0},
		{"clarify with matches", `{"decision":"clarify","matches":[{"restaurant_id":"rst_03","item_id":null}]}`, true, false, 0},
		{"duplicate", `{"decision":"matched","matches":[{"restaurant_id":"rst_03","item_id":null},{"restaurant_id":"rst_03","item_id":null}]}`, true, false, 0},
		{"extra field", `{"decision":"matched","matches":[],"price":1}`, true, false, 0},
		{"trailing", `{"decision":"matched","matches":[]} {}`, true, false, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			client := &http.Client{Transport: testTransport(func(r *http.Request) (*http.Response, error) {
				var payload struct {
					Tools json.RawMessage
					Store bool
					Input []struct{ Role, Content string }
				}
				if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
					t.Fatal(err)
				}
				if payload.Store || len(payload.Tools) != 0 || len(payload.Input) != 1 || payload.Input[0].Role != "user" {
					t.Fatal("unsafe matching request")
				}
				var input struct {
					Query      string
					Candidates []searchCandidate
				}
				if err := json.Unmarshal([]byte(payload.Input[0].Content), &input); err != nil {
					t.Fatal(err)
				}
				if input.Query != "soup" || len(input.Candidates) != len(store.SearchRestaurants("", "", "Şişli")) {
					t.Fatal("candidates not filtered before model request")
				}
				for _, field := range []string{"price_try", "wallet", "available", "rating", "delivery_fee"} {
					if strings.Contains(payload.Input[0].Content, field) {
						t.Fatal("unnecessary facts in matching request")
					}
				}
				text, err := json.Marshal(tt.output)
				if err != nil {
					t.Fatal(err)
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":` + string(text) + `}]}]}`))}, nil
			})}
			got, clarify, err := NewOpenAI(config.OpenAI{APIKey: "test", Model: "test"}, client).matchRestaurants(context.Background(), "soup", "Şişli", store)
			if (err != nil) != tt.wantErr || clarify != tt.clarify || len(got) != tt.count {
				t.Fatalf("got %v clarify=%v error=%v", got, clarify, err)
			}
		})
	}
	// Only an empty delivery candidate set avoids semantic matching.
	model := NewOpenAI(config.OpenAI{}, nil)
	if got, _, err := model.matchRestaurants(context.Background(), "nearby places", "No such district", store); err != nil || len(got) != 0 {
		t.Fatalf("empty candidates: %v %v", got, err)
	}
}
