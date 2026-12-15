package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"slices"
	"sort"
	"testing"
	"time"

	"sofra/internal/tools"
	"sofra/internal/ui"
)

// This opt-in suite exercises all curated English names through actual tool calling.
// Reports retain model-selected IDs; chips explicitly permits clarification.
func TestLiveEnglishSearch(t *testing.T) {
	if os.Getenv("SOFRA_LIVE_SEARCH") != "1" {
		t.Skip("set SOFRA_LIVE_SEARCH=1 for paid API checks")
	}
	var cases []struct {
		Query         string   `json:"query"`
		ItemIDs       []string `json:"item_ids"`
		RestaurantIDs []string `json:"restaurant_ids"`
		AllowClarify  bool     `json:"allow_clarify"`
	}
	data, err := os.ReadFile("../../internal/tools/testdata/english_search.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	cfg := testConfig(t)
	store, err := tools.LoadRestaurants(cfg.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	users, err := tools.LoadUsers(cfg.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	encoder, err := ui.NewEncoder("../../schema/ui_spec.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	type result struct {
		Query     string          `json:"query"`
		UserID    string          `json:"user_id"`
		Want      []string        `json:"expected_ids"`
		Got       []string        `json:"actual_ids"`
		Error     string          `json:"error,omitempty"`
		Arguments json.RawMessage `json:"search_arguments,omitempty"`
		Selection string          `json:"selection,omitempty"`
		Decision  string          `json:"decision"`
		Requests  int             `json:"requests"`
	}
	results := []result{}
	for _, tc := range cases {
		if only := os.Getenv("SOFRA_SEARCH_QUERY"); only != "" && tc.Query != only {
			continue
		}
		owners := []string{}
		all := store.SearchRestaurants("", "", "")
		for _, r := range all {
			matches := slices.Contains(tc.RestaurantIDs, r.ID)
			menu, err := store.GetMenu(r.ID)
			if err != nil {
				t.Fatal(err)
			}
			for _, item := range menu {
				matches = matches || slices.Contains(tc.ItemIDs, item.ItemID)
			}
			if matches {
				owners = append(owners, r.ID)
			}
		}
		row := result{Query: tc.Query, Got: []string{}}
		for _, userID := range []string{"u_ok", "u_lowbalance", "u_unverified", "u_new"} {
			user, err := users.GetUser(userID)
			if err != nil {
				t.Fatal(err)
			}
			want := []string{}
			for _, id := range owners {
				r, err := store.GetRestaurant(id)
				if err != nil {
					t.Fatal(err)
				}
				if slices.Contains(r.DeliveryDistricts, user.District) {
					want = append(want, id)
				}
			}
			if len(want) > 0 {
				row.UserID = userID
				row.Want = want
				break
			}
		}
		if row.UserID == "" {
			t.Fatalf("no reachable owner for %s", tc.Query)
		}
		client := &http.Client{Timeout: 2 * time.Minute, Transport: cartTransport(func(request *http.Request) (*http.Response, error) {
			body, err := io.ReadAll(request.Body)
			if err != nil {
				return nil, err
			}
			request.Body.Close()
			request.Body = io.NopCloser(bytes.NewReader(body))
			var payload struct {
				Text json.RawMessage
			}
			if err := json.Unmarshal(body, &payload); err != nil {
				return nil, err
			}
			row.Requests++
			response, err := http.DefaultTransport.RoundTrip(request)
			if err != nil {
				return response, err
			}
			data, err := io.ReadAll(response.Body)
			response.Body.Close()
			if err != nil {
				return nil, err
			}
			response.Body = io.NopCloser(bytes.NewReader(data))
			var selectionResponse struct {
				Output []struct {
					Type, Name, Arguments string
					Content               []struct{ Type, Text string }
				}
			}
			if err := json.Unmarshal(data, &selectionResponse); err == nil {
				for _, output := range selectionResponse.Output {
					if output.Type == "function_call" && output.Name == "search_restaurants" && json.Valid([]byte(output.Arguments)) {
						row.Arguments = json.RawMessage(output.Arguments)
					}
					for _, content := range output.Content {
						if len(payload.Text) != 0 && content.Type == "output_text" {
							row.Selection = content.Text
						}
					}
				}
			}
			return response, nil
		})}
		response, err := llmResponse(context.Background(), cfg, row.UserID, "Find "+tc.Query+" near me", client)
		if err != nil {
			row.Error = err.Error()
		} else {
			if err := encoder.Encode(io.Discard, response); err != nil {
				row.Error = err.Error()
			}
			row.Decision = response.Audit.Decision
			if (response.Audit.Decision != "answered" && !(tc.AllowClarify && response.Audit.Decision == "clarify")) || response.Audit.Intent != "search_restaurants" {
				row.Error = "unexpected audit decision or intent"
			}
			for _, block := range response.Blocks {
				if card, ok := block.(ui.RestaurantCard); ok {
					row.Got = append(row.Got, card.RestaurantID)
					r, err := store.GetRestaurant(card.RestaurantID)
					if err != nil || r.Name != card.Name || r.Rating != card.Rating || r.DeliveryFeeTRY != card.DeliveryFeeTRY {
						row.Error = "card facts differ from source"
					}
				}
			}
		}
		sort.Strings(row.Want)
		sort.Strings(row.Got)
		if !slices.Equal(row.Want, row.Got) && !(tc.AllowClarify && row.Decision == "clarify" && len(row.Got) == 0) && row.Error == "" {
			row.Error = "restaurant IDs differ"
		}
		if row.Error != "" {
			t.Errorf("%s: %s (want %v got %v)", row.Query, row.Error, row.Want, row.Got)
		}
		t.Logf("checked %s", tc.Query)
		results = append(results, row)
	}
	if path := os.Getenv("SOFRA_SEARCH_REPORT"); path != "" {
		data, err := json.MarshalIndent(results, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, append(data, '\n'), 0644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestLiveSearchNoInventedMeals(t *testing.T) {
	if os.Getenv("SOFRA_LIVE_SEARCH") != "1" {
		t.Skip("set SOFRA_LIVE_SEARCH=1 for paid API checks")
	}
	for _, query := range []string{"lamb soup", "salmon soup", "sugar-free energy drink"} {
		t.Run(query, func(t *testing.T) {
			response, err := llmResponse(context.Background(), testConfig(t), "u_lowbalance", "Find "+query+" near me", &http.Client{Timeout: 2 * time.Minute})
			if err != nil {
				t.Fatal(err)
			}
			if response.Audit.Intent != "search_restaurants" || (response.Audit.Decision != "answered" && response.Audit.Decision != "clarify") {
				t.Fatalf("unexpected audit: %+v", response.Audit)
			}
			if len(response.Blocks) != 1 {
				t.Fatalf("unexpected blocks: %+v", response.Blocks)
			}
			block, ok := response.Blocks[0].(ui.Text)
			if !ok {
				t.Fatalf("unsupported meal returned as restaurant: %+v", response.Blocks)
			}
			if response.Audit.Decision == "answered" && block.Markdown != "No restaurants match these filters for the requested delivery district." {
				t.Fatalf("false success: %+v", response)
			}
		})
	}
}
