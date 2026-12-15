package agent

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"sofra/internal/config"
	"sofra/internal/tools"
)

func TestStandaloneMenu(t *testing.T) {
	store, err := tools.LoadRestaurants("../../data")
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name, output, decision string
		wantErr                bool
	}{
		{"valid", call("m1", "get_menu", `{"restaurant_id":"rst_07"}`), "restaurant_menu", false},
		{"clarify", `{"type":"message","content":[{"type":"output_text","text":"{\"decision\":\"MENU_CLARIFY\"}"}]}`, "menu_clarify", false},
		{"unknown", call("m1", "get_menu", `{"restaurant_id":"made_up"}`), "", true},
		{"null", call("m1", "get_menu", `{"restaurant_id":null}`), "", true},
		{"wrong argument", call("m1", "get_menu", `{"user_id":"u_new"}`), "", true},
		{"extra argument", call("m1", "get_menu", `{"restaurant_id":"rst_07","user_id":"u_new"}`), "", true},
		{"multiple", call("m1", "get_menu", `{"restaurant_id":"rst_07"}`) + "," + call("m2", "get_cart", `{"user_id":"u_new"}`), "", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			calls := 0
			client := &http.Client{Transport: testTransport(func(r *http.Request) (*http.Response, error) {
				calls++
				if calls > 1 {
					t.Fatal("standalone menu must return without acknowledgment")
				}
				var payload struct {
					Input []struct{ Role, Content string }
				}
				if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
					t.Fatal(err)
				}
				if len(payload.Input) != 2 || payload.Input[0].Role != "user" || !strings.Contains(payload.Input[0].Content, "Ege Balık") || strings.Contains(payload.Input[0].Content, "price_try") {
					t.Fatal("invalid reference directory")
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"status":"completed","output":[` + tt.output + `]}`))}, nil
			})}
			// A user outside delivery coverage can still browse this public menu.
			got, err := NewOpenAI(config.OpenAI{APIKey: "test", Model: "test"}, client).ReadQuestion(context.Background(), "u_new", "Üsküdar", "Show Ege Balık's menu", nil, store, nil, nil, nil)
			if (err != nil) != tt.wantErr || got.Decision != tt.decision {
				t.Fatalf("got %+v error %v", got, err)
			}
			if got.Decision == "restaurant_menu" {
				want, err := store.GetMenu("rst_07")
				if err != nil {
					t.Fatal(err)
				}
				if got.RestaurantName != "Ege Balık" || !reflect.DeepEqual(got.Menu, want) {
					t.Fatal("menu facts differ")
				}
			}
		})
	}
}

func TestEmptyStandaloneMenu(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "restaurants.json"), []byte(`{"restaurants":[{"id":"new","name":"New Cafe","menu":[]}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	store, err := tools.LoadRestaurants(dir)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Transport: testTransport(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"status":"completed","output":[` + call("m1", "get_menu", `{"restaurant_id":"new"}`) + `]}`))}, nil
	})}
	got, err := NewOpenAI(config.OpenAI{APIKey: "test", Model: "test"}, client).ReadQuestion(context.Background(), "u_ok", "Kadıköy", "Show New Cafe menu", nil, store, nil, nil, nil)
	if err != nil || got.Decision != "restaurant_menu" || len(got.Menu) != 0 {
		t.Fatalf("empty menu: %+v %v", got, err)
	}
}
