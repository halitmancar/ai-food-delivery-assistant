package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestCheckOpenAI(t *testing.T) {
	call := `{"type":"function_call","name":"get_cart","arguments":"{\"user_id\":\"u_ok\"}"}`
	for _, tt := range []struct {
		name    string
		status  int
		body    string
		wantErr bool
	}{
		{"valid call", 200, `{"status":"completed","output":[` + call + `]}`, false},
		{"text is not a tool call", 200, `{"status":"completed","output":[{"type":"message"}]}`, true},
		{"incomplete", 200, `{"status":"incomplete","output":[` + call + `]}`, true},
		{"wrong user", 200, strings.ReplaceAll(`{"status":"completed","output":[`+call+`]}`, "u_ok", "u_new"), true},
		{"wrong tool", 200, strings.ReplaceAll(`{"status":"completed","output":[`+call+`]}`, "get_cart", "place_order"), true},
		{"multiple calls", 200, `{"status":"completed","output":[` + call + `,` + call + `]}`, true},
		{"invalid JSON", 200, `{`, true},
		{"oversized response", 200, strings.Repeat(" ", (1<<20)+1), true},
		{"invalid arguments", 200, `{"status":"completed","output":[{"type":"function_call","name":"get_cart","arguments":"invalid"}]}`, true},
		{"unauthorized", 401, `secret-test-key`, true},
		{"rate limited", 429, `{}`, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("OPENAI_API_KEY", "secret-test-key")
			t.Setenv("OPENAI_MODEL", "test-model")
			requests := 0
			client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				requests++
				if r.Method != "POST" || r.URL.String() != "https://api.openai.com/v1/responses" || r.Header.Get("Authorization") != "Bearer secret-test-key" {
					t.Fatal("incorrect request destination or authentication")
				}
				var payload map[string]any
				if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
					t.Fatal(err)
				}
				if payload["model"] != "test-model" || payload["store"] != false || payload["max_output_tokens"] != float64(1024) {
					t.Fatal("model override, storage setting, or token limit missing")
				}
				return &http.Response{StatusCode: tt.status, Body: io.NopCloser(strings.NewReader(tt.body)), Header: make(http.Header)}, nil
			})}
			err := run(context.Background(), client)
			if (err != nil) != tt.wantErr {
				t.Fatalf("error = %v, want error: %v", err, tt.wantErr)
			}
			if err != nil && strings.Contains(err.Error(), "secret-test-key") {
				t.Fatal("error exposed API key")
			}
			if requests != 1 {
				t.Fatalf("expected no retries, got %d requests", requests)
			}
		})
	}
}

func TestCheckMissingKeyAndTransportFailure(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "")
	sent := false
	transportErr := errors.New("connection unavailable")
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		sent = true
		return nil, transportErr
	})}
	if err := run(context.Background(), client); err == nil || sent {
		t.Fatal("missing key must fail before sending a request")
	}
	t.Setenv("OPENAI_API_KEY", "test-key")
	if err := run(context.Background(), client); !errors.Is(err, transportErr) {
		t.Fatalf("transport error not preserved: %v", err)
	}
}
