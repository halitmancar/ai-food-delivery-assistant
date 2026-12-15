package agent

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"sofra/internal/config"
	"sofra/internal/tools"
)

func TestSearchReadWorkflow(t *testing.T) {
	store, err := tools.LoadRestaurants("../../data")
	if err != nil {
		t.Fatal(err)
	}
	search := call("s1", "search_restaurants", `{"q":"pizza","cuisine":null,"near_district":null}`)
	complete := `{"type":"message","content":[{"type":"output_text","text":"SEARCH_READY"}]}`
	for _, tt := range []struct {
		name    string
		outputs []string
		wantErr bool
	}{
		{"success", []string{search}, false},
		{"invented cuisine cannot filter", []string{call("s1", "search_restaurants", `{"q":"wrong extracted query","cuisine":"nonexistent cuisine","near_district":null}`)}, false},
		{"empty extracted query still matches", []string{call("s1", "search_restaurants", `{"q":null,"cuisine":null,"near_district":null}`)}, false},
		{"early completion", []string{complete}, true},
		{"changed fields", []string{call("s1", "search_restaurants", `{"q":"pizza","user_id":"other","near_district":null}`)}, true},
		{"missing fields", []string{call("s1", "search_restaurants", `{"q":"pizza"}`)}, true},
		{"multiple calls", []string{search + "," + search}, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			requests, selections := 0, 0
			client := &http.Client{Transport: testTransport(func(r *http.Request) (*http.Response, error) {
				var payload struct {
					Text  json.RawMessage `json:"text"`
					Input []struct{ Role, Content string }
				}
				if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
					t.Fatal(err)
				}
				if strings.Contains(string(payload.Text), `"restaurant_matches"`) {
					selections++
					var input struct {
						Query      string
						Candidates []searchCandidate
					}
					if len(payload.Input) != 1 {
						t.Fatal("missing original question")
					}
					if err := json.Unmarshal([]byte(payload.Input[0].Content), &input); err != nil {
						t.Fatal(err)
					}
					if input.Query != "Is there a pizza place near me?" || len(input.Candidates) != len(store.SearchRestaurants("", "", "Kadıköy")) {
						t.Fatal("question rewritten or candidates filtered by extracted text")
					}
					if selections > 1 {
						t.Fatal("unexpected repeated selection request")
					}
					return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"{\"decision\":\"matched\",\"matches\":[{\"restaurant_id\":\"rst_02\",\"item_id\":null},{\"restaurant_id\":\"rst_11\",\"item_id\":null}]}"}]}]}`))}, nil
				}
				if requests >= len(tt.outputs) {
					t.Fatal("unexpected acknowledgment request")
				}
				body := `{"status":"completed","output":[` + tt.outputs[requests] + `]}`
				requests++
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
			})}
			result, err := NewOpenAI(config.OpenAI{APIKey: "test", Model: "test"}, client).ReadQuestion(context.Background(), "u_ok", "Kadıköy", "Is there a pizza place near me?", nil, store, nil, nil, nil)
			if (err != nil) != tt.wantErr {
				t.Fatalf("unexpected error: %v", err)
			}
			if !tt.wantErr && (result.Decision != "restaurant_search" || !reflect.DeepEqual(result.Restaurants, store.SearchRestaurants("pizza", "", "Kadıköy")) || requests != 1 || selections != 1) {
				t.Fatalf("unexpected search: %+v", result)
			}
		})
	}
}
