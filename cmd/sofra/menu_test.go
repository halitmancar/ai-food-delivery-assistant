package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"sofra/internal/tools"
	"sofra/internal/ui"
)

func TestMenuUI(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test")
	store, err := tools.LoadRestaurants("../../data")
	if err != nil {
		t.Fatal(err)
	}
	encoder, err := ui.NewEncoder("../../schema/ui_spec.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, restaurant := range store.SearchRestaurants("", "", "") {
		t.Run(restaurant.ID, func(t *testing.T) {
			calls := 0
			client := &http.Client{Transport: cartTransport(func(r *http.Request) (*http.Response, error) {
				calls++
				if calls > 1 {
					t.Fatal("unexpected follow-up request")
				}
				args, err := json.Marshal(map[string]string{"restaurant_id": restaurant.ID})
				if err != nil {
					t.Fatal(err)
				}
				quoted, err := json.Marshal(string(args))
				if err != nil {
					t.Fatal(err)
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"status":"completed","output":[{"type":"function_call","call_id":"m1","name":"get_menu","arguments":` + string(quoted) + `}]}`))}, nil
			})}
			response, err := llmResponse(context.Background(), testConfig(t), "u_unverified", "Show "+restaurant.Name+" menu", client)
			if err != nil {
				t.Fatal(err)
			}
			want, err := store.GetMenu(restaurant.ID)
			if err != nil {
				t.Fatal(err)
			}
			if response.Audit.Intent != "get_menu" || response.Audit.Decision != "answered" || len(response.Blocks) != len(want)+1 {
				t.Fatalf("unexpected menu response: %+v", response)
			}
			heading, ok := response.Blocks[0].(ui.Text)
			if !ok || heading.Markdown != "Menu for "+restaurant.Name {
				t.Fatal("wrong menu heading")
			}
			for i, item := range want {
				got, ok := response.Blocks[i+1].(ui.MenuItem)
				if !ok || got != (ui.MenuItem{Type: "menu_item", ItemID: item.ItemID, Name: item.Name, PriceTRY: item.PriceTRY, Category: item.Category, Available: item.Available, AgeRestricted: item.AgeRestricted}) {
					t.Fatalf("menu item changed: %+v", got)
				}
			}
			var output bytes.Buffer
			if err := encoder.Encode(&output, response); err != nil {
				t.Fatal(err)
			}
		})
	}
}
