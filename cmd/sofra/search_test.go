package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"sofra/internal/ui"
)

func TestRestaurantSearchUI(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test")
	for _, userID := range []string{"u_ok", "u_lowbalance"} {
		requests := 0
		client := &http.Client{Transport: cartTransport(func(r *http.Request) (*http.Response, error) {
			requests++
			if requests > 2 {
				t.Fatal("unexpected acknowledgment request")
			}
			var payload map[string]json.RawMessage
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(payload["text"]), `"restaurant_matches"`) {
				if userID == "u_lowbalance" {
					return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"{\"decision\":\"matched\",\"matches\":[]}"}]}]}`))}, nil
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"{\"decision\":\"matched\",\"matches\":[{\"restaurant_id\":\"rst_02\",\"item_id\":null},{\"restaurant_id\":\"rst_11\",\"item_id\":null}]}"}]}]}`))}, nil
			}
			output := `{"type":"function_call","call_id":"s1","name":"search_restaurants","arguments":"{\"q\":\"pizza\",\"cuisine\":null,\"near_district\":null}"}`
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"status":"completed","output":[` + output + `]}`)), Header: make(http.Header)}, nil
		})}
		response, err := llmResponse(context.Background(), testConfig(t), userID, "Is there a pizza place near me?", client)
		if err != nil {
			t.Fatal(err)
		}
		if requests != 2 || response.Audit.Decision != "answered" || response.Audit.Intent != "search_restaurants" {
			t.Fatal("incorrect audit")
		}
		if userID == "u_ok" {
			if len(response.Blocks) != 2 {
				t.Fatal("expected two pizza restaurants")
			}
			for i, id := range []string{"rst_11", "rst_02"} {
				card, ok := response.Blocks[i].(ui.RestaurantCard)
				if !ok || card.RestaurantID != id {
					t.Fatal("wrong card order")
				}
			}
		} else if len(response.Blocks) != 1 {
			t.Fatal("expected no-match text")
		} else if _, ok := response.Blocks[0].(ui.Text); !ok {
			t.Fatal("no-match must be text")
		}
		encoder, err := ui.NewEncoder("../../schema/ui_spec.schema.json")
		if err != nil {
			t.Fatal(err)
		}
		var output bytes.Buffer
		if err := encoder.Encode(&output, response); err != nil {
			t.Fatal(err)
		}
	}
}

func TestSearchClarificationUI(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test")
	requests := 0
	client := &http.Client{Transport: cartTransport(func(r *http.Request) (*http.Response, error) {
		requests++
		output := `{"type":"function_call","call_id":"s1","name":"search_restaurants","arguments":"{\"q\":\"chips\",\"cuisine\":null,\"near_district\":null}"}`
		if requests == 2 {
			output = `{"type":"message","content":[{"type":"output_text","text":"{\"decision\":\"clarify\",\"matches\":[]}"}]}`
		}
		if requests > 2 {
			t.Fatal("clarification must not request completion")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"status":"completed","output":[` + output + `]}`))}, nil
	})}
	response, err := llmResponse(context.Background(), testConfig(t), "u_ok", "Find chips near me", client)
	if err != nil {
		t.Fatal(err)
	}
	if requests != 2 || response.Audit.Decision != "clarify" || response.Audit.Intent != "search_restaurants" || len(response.Blocks) != 1 {
		t.Fatalf("unexpected clarification: %+v", response)
	}
	if _, ok := response.Blocks[0].(ui.Text); !ok {
		t.Fatal("clarification must not emit restaurant cards")
	}
	encoder, err := ui.NewEncoder("../../schema/ui_spec.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	if err := encoder.Encode(&output, response); err != nil {
		t.Fatal(err)
	}
}
