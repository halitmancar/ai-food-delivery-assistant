package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"sofra/internal/config"
)

// OpenAI shares the Responses transport between the diagnostic and cart loop.
type OpenAI struct {
	config     config.OpenAI
	httpClient *http.Client
}

func NewOpenAI(cfg config.OpenAI, httpClient *http.Client) *OpenAI {
	return &OpenAI{config: cfg, httpClient: httpClient}
}

// ModelResponse preserves all output items, including reasoning, for continuation.
type ModelResponse struct {
	Status string            `json:"status"`
	Output []json.RawMessage `json:"output"`
}

type FunctionCall struct {
	Type      string `json:"type"`
	CallID    string `json:"call_id"`
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

func (r ModelResponse) FunctionCalls() ([]FunctionCall, error) {
	var calls []FunctionCall
	for _, raw := range r.Output {
		var item FunctionCall
		if err := json.Unmarshal(raw, &item); err != nil {
			return nil, fmt.Errorf("decode response item: %w", err)
		}
		if item.Type == "function_call" {
			calls = append(calls, item)
		}
	}
	return calls, nil
}

// Respond makes one request with no automatic retries. The caller owns its timeout.
func (c *OpenAI) Respond(ctx context.Context, payload map[string]any) (ModelResponse, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return ModelResponse{}, fmt.Errorf("encode OpenAI request: %w", err)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://api.openai.com/v1/responses", bytes.NewReader(body))
	if err != nil {
		return ModelResponse{}, fmt.Errorf("create OpenAI request: %w", err)
	}
	request.Header.Set("Authorization", "Bearer "+c.config.APIKey)
	request.Header.Set("Content-Type", "application/json")
	response, err := c.httpClient.Do(request)
	if err != nil {
		return ModelResponse{}, fmt.Errorf("send OpenAI request: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return ModelResponse{}, fmt.Errorf("OpenAI returned HTTP %d; check API key, model access, quota, and request compatibility", response.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, (1<<20)+1))
	if err != nil {
		return ModelResponse{}, fmt.Errorf("read OpenAI response: %w", err)
	}
	if len(data) > 1<<20 {
		return ModelResponse{}, fmt.Errorf("OpenAI response exceeds 1 MiB")
	}
	var result ModelResponse
	if err := json.Unmarshal(data, &result); err != nil {
		return ModelResponse{}, fmt.Errorf("decode OpenAI response: %w", err)
	}
	if result.Status != "completed" {
		return ModelResponse{}, fmt.Errorf("OpenAI response was not completed")
	}
	return result, nil
}

// responseText accepts a single text message and optional reasoning, never tools.
func responseText(result ModelResponse) (string, error) {
	text := ""
	for _, raw := range result.Output {
		var item struct {
			Type    string `json:"type"`
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		}
		if err := json.Unmarshal(raw, &item); err != nil {
			return "", fmt.Errorf("decode final message: %w", err)
		}
		if item.Type == "reasoning" {
			continue
		}
		if item.Type != "message" {
			return "", fmt.Errorf("unexpected output item in text response")
		}
		if text != "" || len(item.Content) != 1 || item.Content[0].Type != "output_text" || strings.TrimSpace(item.Content[0].Text) == "" {
			return "", fmt.Errorf("expected one text response message")
		}
		text = strings.TrimSpace(item.Content[0].Text)
	}
	if text == "" {
		return "", fmt.Errorf("model returned no completion message")
	}
	return text, nil
}
