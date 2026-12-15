package main

import (
	"context"
	"net/http"
	"sofra/internal/config"
	"sofra/internal/ui"
	"time"
)

// llmResponse keeps read-only tests focused on one response rather than CLI I/O.
func llmResponse(ctx context.Context, cfg config.Config, userID, question string, client *http.Client) (ui.Response, error) {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Minute)
	defer cancel()
	read, model, err := routeLLMQuestion(ctx, cfg, userID, question, client)
	if err != nil {
		return llmFailure(userID, "answer_question", err)
	}
	return llmReadResponse(ctx, cfg, userID, question, model, read)
}
