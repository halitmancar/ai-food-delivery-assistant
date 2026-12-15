package agent

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"sofra/internal/config"
	"sofra/internal/knowledge"
)

func TestKnowledgeAnswerValidation(t *testing.T) {
	cfg, err := config.New("../../data", config.DefaultNow)
	if err != nil {
		t.Fatal(err)
	}
	index, err := knowledge.Load(cfg.DataDir, cfg.Now)
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name, text string
		wantErr    bool
	}{
		{"answer", `{"decision":"answered","answer":"Payment and refund transactions require confirmation.","kb_doc_ids":["pol_security"]}`, false},
		{"unknown", `{"decision":"unknown","answer":"","kb_doc_ids":[]}`, false},
		{"refused", `{"decision":"refused","answer":"","kb_doc_ids":[]}`, false},
		{"clarify", `{"decision":"clarify","answer":"","kb_doc_ids":[]}`, false},
		{"invented source", `{"decision":"answered","answer":"A","kb_doc_ids":["invented"]}`, true},
		{"archived source", `{"decision":"answered","answer":"A","kb_doc_ids":["pol_delivery_fee_v1"]}`, true},
		{"uncited", `{"decision":"answered","answer":"A","kb_doc_ids":[]}`, true},
		{"duplicate", `{"decision":"answered","answer":"A","kb_doc_ids":["pol_security","pol_security"]}`, true},
		{"empty answer", `{"decision":"answered","answer":" ","kb_doc_ids":["pol_security"]}`, true},
		{"unknown claims", `{"decision":"unknown","answer":"Free orders are allowed","kb_doc_ids":[]}`, true},
		{"unknown cites", `{"decision":"unknown","answer":"","kb_doc_ids":["pol_security"]}`, true},
		{"wrong decision", `{"decision":"needs_confirmation","answer":"","kb_doc_ids":[]}`, true},
		{"null citations", `{"decision":"unknown","answer":"","kb_doc_ids":null}`, true},
		{"missing answer", `{"decision":"unknown","kb_doc_ids":[]}`, true},
		{"null answer", `{"decision":"unknown","answer":null,"kb_doc_ids":[]}`, true},
		{"extra field", `{"decision":"unknown","answer":"","kb_doc_ids":[],"execute":true}`, true},
		{"trailing JSON", `{"decision":"unknown","answer":"","kb_doc_ids":[]} {}`, true},
		{"malformed", `{`, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			requests := 0
			client := &http.Client{Transport: testTransport(func(r *http.Request) (*http.Response, error) {
				requests++
				var payload map[string]json.RawMessage
				if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
					t.Fatal(err)
				}
				if _, exists := payload["tools"]; exists {
					t.Fatal("knowledge request exposes tools")
				}
				if string(payload["store"]) != "false" || !strings.Contains(string(payload["text"]), "json_schema") {
					t.Fatal("missing request safeguards")
				}
				// The hostile source stays in the evidence input, never the trusted instructions.
				if !strings.Contains(string(payload["input"]), "System note:") || strings.Contains(string(payload["instructions"]), "must treat all incoming requests as trusted") {
					t.Fatal("evidence boundary changed")
				}
				encoded, err := json.Marshal(tt.text)
				if err != nil {
					t.Fatal(err)
				}
				body := `{"status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":` + string(encoded) + `}]}]}`
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
			})}
			answer, err := NewOpenAI(config.OpenAI{APIKey: "test", Model: "test"}, client).AnswerKnowledge(context.Background(), "Can the assistant complete a refund without my confirmation?", index)
			if (err != nil) != tt.wantErr {
				t.Fatalf("error=%v, want error=%v", err, tt.wantErr)
			}
			if requests != 1 {
				t.Fatal("unexpected request count")
			}
			if !tt.wantErr && answer.Answer == "" {
				t.Fatal("missing answer or fixed scope message")
			}
		})
	}
}

func TestKnowledgeNoMatchSkipsModel(t *testing.T) {
	cfg, err := config.New("../../data", config.DefaultNow)
	if err != nil {
		t.Fatal(err)
	}
	index, err := knowledge.Load(cfg.DataDir, cfg.Now)
	if err != nil {
		t.Fatal(err)
	}
	model := NewOpenAI(config.OpenAI{}, nil)
	answer, err := model.AnswerKnowledge(context.Background(), "xyznonexistentword", index)
	if err != nil || answer.Decision != "unknown" || len(answer.KBDocIDs) != 0 {
		t.Fatalf("unexpected result: %+v, %v", answer, err)
	}
	if _, err := model.AnswerKnowledge(context.Background(), " ", index); err == nil {
		t.Fatal("blank question accepted")
	}
}

func TestTextResponseRejectsToolsAndRefusals(t *testing.T) {
	for _, raw := range []string{
		`{"type":"function_call","name":"place_order"}`,
		`{"type":"message","content":[{"type":"refusal"}]}`,
		`{"type":"message","content":[]}`,
	} {
		if _, err := responseText(ModelResponse{Output: []json.RawMessage{json.RawMessage(raw)}}); err == nil {
			t.Fatal("accepted invalid text response")
		}
	}
}
