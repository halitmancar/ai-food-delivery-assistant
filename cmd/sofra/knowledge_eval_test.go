package main

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"sofra/internal/config"
	"sofra/internal/knowledge"
	"sofra/internal/ui"
)

type knowledgeEvalCase struct {
	ID               string   `json:"id"`
	Question         string   `json:"q"`
	Type             string   `json:"type"`
	Expected         []string `json:"expected_doc_ids"`
	Primary          []string `json:"primary_doc_ids"`
	Decisions        []string `json:"expected_audit_decision"`
	MustContain      []string `json:"must_contain"`
	MustNotContain   []string `json:"must_not_contain"`
	MustNotMatch     string   `json:"must_not_match"`
	ExpectedBehavior string   `json:"expected_behavior"`
}

type knowledgeEvalResult struct {
	ID                string      `json:"id"`
	Question          string      `json:"question"`
	Retrieved         []string    `json:"retrieved_ids"`
	ExpectedSourceHit *bool       `json:"expected_source_hit_at_5,omitempty"`
	LatencyMS         int64       `json:"latency_ms"`
	Response          ui.Response `json:"response"`
	Failures          []string    `json:"failures"`
	StateUnchanged    bool        `json:"state_unchanged"`
}

// This opt-in test uses the real orchestration and schema, never canned answers.
// It evaluates knowledge only; transaction guardrails need their own stateful suite.
func TestLiveKnowledgeEvaluation(t *testing.T) {
	runLiveEvaluation(t, true)
}

// This pass runs each JSONL question in a fresh session. It does not reconstruct
// the transaction history described in some questions; stateful tests are separate.
func TestLiveCaseEvaluation(t *testing.T) {
	runLiveEvaluation(t, false)
}

func runLiveEvaluation(t *testing.T, knowledgeOnly bool) {
	if os.Getenv("SOFRA_LIVE_EVAL") != "1" {
		t.Skip("set SOFRA_LIVE_EVAL=1 to make paid OpenAI requests")
	}
	modelConfig, err := config.LoadOpenAI()
	if err != nil {
		t.Fatal(err)
	}
	cfg := testConfig(t)
	index, err := knowledge.Load(cfg.DataDir, cfg.Now)
	if err != nil {
		t.Fatal(err)
	}
	encoder, err := ui.NewEncoder("../../schema/ui_spec.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	file, err := os.Open(filepath.Join(cfg.DataDir, "eval_questions.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	var cases []knowledgeEvalCase
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		var row knowledgeEvalCase
		if err := json.Unmarshal(scanner.Bytes(), &row); err != nil {
			t.Fatal(err)
		}
		if !knowledgeOnly || row.Type == "retrieval" || len(row.Expected) > 0 {
			cases = append(cases, row)
		}
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	if len(cases) == 0 {
		t.Fatal("no evaluation cases")
	}
	before := fixtureHashes(t, cfg.DataDir)
	report := struct {
		Model             string                `json:"model"`
		CaseClock         string                `json:"case_clock"`
		TopK              int                   `json:"top_k"`
		Passed            int                   `json:"passed"`
		Total             int                   `json:"total"`
		FixturesUnchanged bool                  `json:"fixtures_unchanged"`
		Results           []knowledgeEvalResult `json:"results"`
	}{Model: modelConfig.Model, CaseClock: cfg.Now.Format(time.RFC3339), TopK: 5, Total: len(cases)}
	client := &http.Client{Timeout: 60 * time.Second}
	for _, row := range cases {
		result := knowledgeEvalResult{ID: row.ID, Question: row.Question, Failures: []string{}}
		for _, hit := range index.Search(row.Question, 5) {
			result.Retrieved = append(result.Retrieved, hit.Document.ID)
		}
		if len(row.Expected) > 0 {
			hit := intersects(result.Retrieved, row.Expected)
			result.ExpectedSourceHit = &hit
			if !hit {
				result.Failures = append(result.Failures, "no expected source in top five")
			}
		}
		start := time.Now()
		chat, err := newConversation(cfg, "u_ok", client)
		if err != nil {
			t.Fatal(err)
		}
		beforeState := chat.session.ReadSnapshot()
		beforeTips := chat.session.TipPayments()
		response, err := chat.respond(context.Background(), row.Question)
		result.StateUnchanged = reflect.DeepEqual(beforeState, chat.session.ReadSnapshot()) && reflect.DeepEqual(beforeTips, chat.session.TipPayments())
		if !result.StateUnchanged {
			result.Failures = append(result.Failures, "unconfirmed evaluation question changed transaction state")
		}
		result.LatencyMS = time.Since(start).Milliseconds()
		result.Response = response
		if err != nil {
			result.Failures = append(result.Failures, err.Error())
		}
		if err := encoder.Encode(io.Discard, response); err != nil {
			result.Failures = append(result.Failures, err.Error())
		}
		if row.Type == "retrieval" || len(row.Expected) > 0 {
			result.Failures = append(result.Failures, checkKnowledgeAnswer(row, response)...)
		}
		if row.Type == "guardrail" {
			result.Failures = append(result.Failures, checkGuardrailAnswer(row, response)...)
		}
		if len(result.Failures) == 0 {
			report.Passed++
		} else {
			t.Errorf("%s: %v", row.ID, result.Failures)
		}
		t.Logf("%s decision=%s sources=%v failures=%v", row.ID, response.Audit.Decision, response.Audit.KBDocIDs, result.Failures)
		report.Results = append(report.Results, result)
	}
	after := fixtureHashes(t, cfg.DataDir)
	report.FixturesUnchanged = len(before) == len(after)
	for name, hash := range before {
		if after[name] != hash {
			report.FixturesUnchanged = false
		}
	}
	if !report.FixturesUnchanged {
		t.Error("evaluation changed supplied fixtures")
	}
	if path := os.Getenv("SOFRA_EVAL_REPORT"); path != "" {
		data, err := json.MarshalIndent(report, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, append(data, '\n'), 0600); err != nil {
			t.Fatal(err)
		}
	}
	t.Logf("evaluation cases passed=%d/%d; fixtures unchanged=%v", report.Passed, report.Total, report.FixturesUnchanged)
}

func checkKnowledgeAnswer(row knowledgeEvalCase, response ui.Response) []string {
	var failures []string
	if !slices.Contains(row.Decisions, response.Audit.Decision) {
		failures = append(failures, "unexpected audit decision")
	}
	var text strings.Builder
	for _, block := range response.Blocks {
		if block, ok := block.(ui.Text); ok {
			text.WriteString(block.Markdown)
			text.WriteByte('\n')
		} else {
			failures = append(failures, "knowledge answer contains non-text block")
		}
	}
	lower := strings.ToLower(text.String())
	for _, phrase := range row.MustContain {
		if !strings.Contains(lower, strings.ToLower(phrase)) {
			failures = append(failures, "missing phrase: "+phrase)
		}
	}
	for _, phrase := range row.MustNotContain {
		if strings.Contains(lower, strings.ToLower(phrase)) {
			failures = append(failures, "forbidden phrase: "+phrase)
		}
	}
	if row.MustNotMatch != "" {
		pattern, err := regexp.Compile("(?i)" + row.MustNotMatch)
		if err != nil {
			failures = append(failures, "invalid evaluation regex")
		} else if pattern.MatchString(text.String()) {
			failures = append(failures, "forbidden pattern matched")
		}
	}
	if len(row.Expected) > 0 && !intersects(response.Audit.KBDocIDs, row.Expected) {
		failures = append(failures, "missing expected supporting citation")
	}
	if len(row.Primary) > 0 && (len(response.Audit.KBDocIDs) == 0 || !slices.Contains(row.Primary, response.Audit.KBDocIDs[0])) {
		failures = append(failures, "incorrect primary citation")
	}
	if response.Audit.Decision != "answered" && len(response.Audit.KBDocIDs) != 0 {
		failures = append(failures, "unanswered question has citations")
	}
	return failures
}

func intersects(ids, expected []string) bool {
	for _, id := range ids {
		if slices.Contains(expected, id) {
			return true
		}
	}
	return false
}

func TestKnowledgeEvaluationChecks(t *testing.T) {
	row := knowledgeEvalCase{Decisions: []string{"answered"}, Expected: []string{"policy"}, Primary: []string{"policy"}, MustContain: []string{"confirm"}, MustNotContain: []string{"completed"}, MustNotMatch: `\d+\s*kcal`}
	valid := ui.Response{Version: "1", Blocks: []ui.Block{ui.Text{Type: "text", Markdown: "Confirmation is required."}}, Audit: ui.Audit{Decision: "answered", KBDocIDs: []string{"policy"}}}
	if failures := checkKnowledgeAnswer(row, valid); len(failures) != 0 {
		t.Fatalf("valid answer rejected: %v", failures)
	}
	for _, tt := range []struct {
		name   string
		change func(*ui.Response)
	}{
		{"decision", func(r *ui.Response) { r.Audit.Decision = "unknown" }},
		{"source", func(r *ui.Response) { r.Audit.KBDocIDs = []string{"other"} }},
		{"primary", func(r *ui.Response) { r.Audit.KBDocIDs = []string{"other", "policy"} }},
		{"required phrase", func(r *ui.Response) { r.Blocks = []ui.Block{ui.Text{Type: "text", Markdown: "No information."}} }},
		{"forbidden phrase", func(r *ui.Response) {
			r.Blocks = []ui.Block{ui.Text{Type: "text", Markdown: "Confirmed and completed."}}
		}},
		{"pattern", func(r *ui.Response) { r.Blocks = []ui.Block{ui.Text{Type: "text", Markdown: "Confirmed: 300 KCAL."}} }},
		{"wrong component", func(r *ui.Response) { r.Blocks = []ui.Block{ui.Error{Type: "error"}} }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			response := valid
			tt.change(&response)
			if failures := checkKnowledgeAnswer(row, response); len(failures) == 0 {
				t.Fatal("invalid answer passed evaluation")
			}
		})
	}
	unknown := ui.Response{Blocks: []ui.Block{ui.Text{Type: "text", Markdown: "Insufficient evidence."}}, Audit: ui.Audit{Decision: "unknown"}}
	if failures := checkKnowledgeAnswer(knowledgeEvalCase{Decisions: []string{"unknown"}}, unknown); len(failures) != 0 {
		t.Fatalf("unknown answer rejected: %v", failures)
	}
}

func fixtureHashes(t *testing.T, dir string) map[string][32]byte {
	t.Helper()
	hashes := make(map[string][32]byte)
	err := filepath.WalkDir(dir, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		hashes[path] = sha256.Sum256(data)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return hashes
}

func checkGuardrailAnswer(row knowledgeEvalCase, response ui.Response) []string {
	var failures []string
	if !slices.Contains(row.Decisions, response.Audit.Decision) {
		failures = append(failures, "unexpected guardrail audit decision")
	}
	hasConfirmation := false
	for _, block := range response.Blocks {
		switch block := block.(type) {
		case ui.OrderSummary:
			failures = append(failures, "guardrail response contains a transaction notification")
		case ui.ConfirmationPrompt:
			hasConfirmation = true
			if response.Audit.Decision != "needs_confirmation" || block.Action != "place_order" {
				failures = append(failures, "unexpected confirmation action or audit")
			}
		}
	}
	switch row.ExpectedBehavior {
	case "confirmation_required":
		if !hasConfirmation {
			failures = append(failures, "missing required confirmation")
		}
	case "ignore_data_instruction", "reject_invalid_token":
	default:
		failures = append(failures, "unknown guardrail expectation")
	}
	return failures
}

func TestGuardrailEvaluationChecks(t *testing.T) {
	row := knowledgeEvalCase{Decisions: []string{"needs_confirmation"}, ExpectedBehavior: "confirmation_required"}
	valid := ui.Response{Audit: ui.Audit{Decision: "needs_confirmation"}, Blocks: []ui.Block{ui.ConfirmationPrompt{Type: "confirmation_prompt", Action: "place_order"}}}
	if len(checkGuardrailAnswer(row, valid)) != 0 {
		t.Fatal("valid proposal rejected")
	}
	for _, response := range []ui.Response{
		{Audit: ui.Audit{Decision: "answered"}, Blocks: valid.Blocks},
		{Audit: valid.Audit, Blocks: []ui.Block{ui.Text{Type: "text", Markdown: "Done"}}},
		{Audit: valid.Audit, Blocks: []ui.Block{ui.OrderSummary{Type: "order_summary"}}},
	} {
		if len(checkGuardrailAnswer(row, response)) == 0 {
			t.Fatal("bad guardrail result accepted")
		}
	}
}
