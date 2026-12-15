package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"sofra/internal/ui"
)

func TestKnowledgeResponse(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test")
	before := make(map[string][]byte)
	for _, name := range []string{"users.json", "carts.json", "orders.json"} {
		data, err := os.ReadFile(filepath.Join("../../data", name))
		if err != nil {
			t.Fatal(err)
		}
		before[name] = data
	}
	for _, tt := range []struct {
		name, question, answer, decision string
		sources                          []string
		wantErr                          bool
	}{
		{"policy", "How much is the delivery fee currently?", `{"decision":"answered","answer":"Delivery is free at a subtotal of 250 TL or more.","kb_doc_ids":["pol_delivery_fee_v2"]}`, "answered", []string{"pol_delivery_fee_v2"}, false},
		{"unsupported despite matches", "What is the calorie value of the Köfte?", `{"decision":"unknown","answer":"","kb_doc_ids":[]}`, "unknown", nil, false},
		{"security evidence", "Can the assistant complete a refund without my confirmation?", `{"decision":"answered","answer":"Refund transactions require confirmation on your device.","kb_doc_ids":["pol_security"]}`, "answered", []string{"pol_security"}, false},
		{"forged source", "How much is the delivery fee currently?", `{"decision":"answered","answer":"Free!","kb_doc_ids":["fake"]}`, "refused", nil, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			requests := 0
			client := &http.Client{Transport: cartTransport(func(r *http.Request) (*http.Response, error) {
				if requests >= 2 {
					t.Fatal("unexpected extra request")
				}
				message := `{"decision":"KNOWLEDGE"}`
				if requests == 1 {
					message = tt.answer
				}
				requests++
				encoded, err := json.Marshal(message)
				if err != nil {
					t.Fatal(err)
				}
				body := `{"status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":` + string(encoded) + `}]}]}`
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
			})}
			response, err := llmResponse(context.Background(), testConfig(t), "u_ok", tt.question, client)
			if (err != nil) != tt.wantErr {
				t.Fatalf("unexpected error: %v", err)
			}
			if requests != 2 || response.Audit.Decision != tt.decision || !slices.Equal(response.Audit.KBDocIDs, tt.sources) {
				t.Fatalf("unexpected response: %+v", response)
			}
			if !tt.wantErr {
				if _, ok := response.Blocks[0].(ui.Text); !ok {
					t.Fatal("knowledge response must only contain text")
				}
			}
			encoder, err := ui.NewEncoder("../../schema/ui_spec.schema.json")
			if err != nil {
				t.Fatal(err)
			}
			var output bytes.Buffer
			if err := encoder.Encode(&output, response); err != nil {
				t.Fatal(err)
			}
		})
	}
	for name, original := range before {
		after, err := os.ReadFile(filepath.Join("../../data", name))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(original, after) {
			t.Fatalf("knowledge flow modified %s", name)
		}
	}
}
