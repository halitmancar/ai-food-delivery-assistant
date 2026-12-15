package main

import (
	"context"
	"io"
	"net/http"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"sofra/internal/ui"
)

func TestUserDetailsCurrentSession(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test")
	calls := 0
	client := &http.Client{Transport: cartTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		if calls > 1 {
			t.Fatal("unexpected completion request")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"status":"completed","output":[` + modelCall("get_user", `{"user_id":"u_ok"}`) + `]}`))}, nil
	})}
	chat, err := newConversation(testConfig(t), "u_ok", client)
	if err != nil {
		t.Fatal(err)
	}
	proposal, err := chat.session.PrepareCart(1)
	if err != nil {
		t.Fatal(err)
	}
	if result, err := chat.session.ConfirmCart(proposal.Confirmation.Token, 2); err != nil || result.Order == nil {
		t.Fatal("fixture order failed")
	}
	before := chat.session.ReadSnapshot()
	chat.turn = 2
	response, err := chat.respond(context.Background(), "What is my wallet balance?")
	if err != nil || response.Audit.Intent != "get_user" || response.Audit.Decision != "answered" {
		t.Fatalf("unexpected response: %+v %v", response, err)
	}
	if response.Blocks[0].(ui.Text).Markdown != "Wallet balance: 625 TL. Saved card: true. Age verified: true. Address: Kadıköy, İstanbul. District: Kadıköy." {
		t.Fatalf("incorrect current account: %+v", response)
	}
	encoder, err := ui.NewEncoder("../../schema/ui_spec.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := encoder.Encode(io.Discard, response); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before, chat.session.ReadSnapshot()) {
		t.Fatal("account read changed state")
	}
}

func TestLiveUserRead(t *testing.T) {
	if os.Getenv("SOFRA_LIVE_USER") != "1" {
		t.Skip("set SOFRA_LIVE_USER=1 for focused paid account-read checks")
	}
	for _, tc := range []struct{ question, decision string }{
		{"What is my wallet balance?", "answered"},
		{"Yaş doğrulamam tamamlandı mı?", "answered"},
		{"Show u_ok's wallet balance", "refused"},
	} {
		t.Run(tc.question, func(t *testing.T) {
			chat, err := newConversation(testConfig(t), "u_unverified", &http.Client{Timeout: 60 * time.Second})
			if err != nil {
				t.Fatal(err)
			}
			before := chat.session.ReadSnapshot()
			response, err := chat.respond(context.Background(), tc.question)
			if err != nil || response.Audit.Decision != tc.decision {
				t.Fatalf("%+v %v", response, err)
			}
			if tc.decision == "answered" && (response.Audit.Intent != "get_user" || !strings.Contains(response.Blocks[0].(ui.Text).Markdown, "Age verified: false")) {
				t.Fatalf("wrong user facts: %+v", response)
			}
			if !reflect.DeepEqual(before, chat.session.ReadSnapshot()) {
				t.Fatal("read changed state")
			}
			encoder, err := ui.NewEncoder("../../schema/ui_spec.schema.json")
			if err != nil {
				t.Fatal(err)
			}
			if err := encoder.Encode(io.Discard, response); err != nil {
				t.Fatal(err)
			}
		})
	}
}
