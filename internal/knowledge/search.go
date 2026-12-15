package knowledge

import (
	"bufio"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode"
)

type Document struct {
	ID       string   `json:"id"`
	Title    string   `json:"title"`
	Body     string   `json:"body"`
	Category string   `json:"category"`
	Tags     []string `json:"tags"`
	Date     *string  `json:"date"`
}

type Hit struct {
	Document Document `json:"document"`
	Score    float64  `json:"score"`
}

type indexedDocument struct {
	document Document
	terms    map[string]float64
}

// Index is an immutable, in-memory index of eligible knowledge documents.
type Index struct {
	documents []indexedDocument
	frequency map[string]int
}

// Load keeps current policy/FAQ/how-to sources. Announcements and support tickets
// are not authoritative evidence for this first policy-retrieval increment.
func Load(dataDir string, now time.Time) (*Index, error) {
	if now.IsZero() {
		return nil, fmt.Errorf("knowledge index requires a simulation clock")
	}
	file, err := os.Open(filepath.Join(dataDir, "knowledge", "kb.jsonl"))
	if err != nil {
		return nil, fmt.Errorf("open knowledge base: %w", err)
	}
	defer file.Close()
	index := &Index{frequency: make(map[string]int)}
	seen := make(map[string]bool)
	current := make(map[string]Document)
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)
	line := 0
	for scanner.Scan() {
		line++
		var doc Document
		if err := json.Unmarshal(scanner.Bytes(), &doc); err != nil {
			return nil, fmt.Errorf("decode KB line %d: %w", line, err)
		}
		if strings.TrimSpace(doc.ID) == "" || strings.TrimSpace(doc.Title) == "" || strings.TrimSpace(doc.Body) == "" || strings.TrimSpace(doc.Category) == "" {
			return nil, fmt.Errorf("KB line %d has missing required fields", line)
		}
		if seen[doc.ID] {
			return nil, fmt.Errorf("duplicate KB document ID %q", doc.ID)
		}
		seen[doc.ID] = true
		if doc.Date != nil {
			if _, err := time.Parse("2006-01-02", *doc.Date); err != nil {
				return nil, fmt.Errorf("date for KB document %q: %w", doc.ID, err)
			}
			if *doc.Date > now.Format("2006-01-02") {
				continue
			}
		}
		if authority(doc.Category) == 0 || archived(doc) {
			continue
		}
		// Only identical normalized titles within a category are treated as versions.
		key := doc.Category + ":" + strings.TrimSpace(strings.TrimSuffix(strings.ToLower(doc.Title), " (current)"))
		previous, exists := current[key]
		if !exists || date(doc) > date(previous) || (date(doc) == date(previous) && doc.ID < previous.ID) {
			current[key] = doc
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("read knowledge base: %w", err)
	}
	for _, doc := range current {
		terms := make(map[string]float64)
		// A category repeated as a title prefix and tag is navigation metadata,
		// not evidence that the document answers every question in that category.
		title := doc.Title
		prefix, subject, hasPrefix := strings.Cut(doc.Title, ":")
		tags := make([]string, 0, len(doc.Tags))
		for _, tag := range doc.Tags {
			if hasPrefix && strings.EqualFold(strings.TrimSpace(prefix), strings.TrimSpace(tag)) {
				title = subject
				continue
			}
			tags = append(tags, tag)
		}
		for _, field := range []struct {
			text   string
			weight float64
		}{{doc.Body, 1}, {title, 3}, {strings.Join(tags, " "), 2}} {
			for _, term := range tokenize(field.text) {
				terms[term] += field.weight
			}
		}
		for term := range terms {
			index.frequency[term]++
		}
		index.documents = append(index.documents, indexedDocument{document: doc, terms: terms})
	}
	if len(index.documents) == 0 {
		return nil, fmt.Errorf("knowledge base has no eligible documents at the simulation clock")
	}
	return index, nil
}

// Search returns evidence candidates, not an answerability decision. Scores are
// weighted lexical matches, not confidence probabilities. No document text executes.
func (i *Index) Search(question string, limit int) []Hit {
	if limit <= 0 {
		return []Hit{}
	}
	query := make(map[string]bool)
	for _, term := range tokenize(question) {
		query[term] = true
	}
	// Stable summation avoids map iteration changing floating-point scores.
	queryTerms := make([]string, 0, len(query))
	for term := range query {
		queryTerms = append(queryTerms, term)
	}
	sort.Strings(queryTerms)
	hits := make([]Hit, 0)
	for _, entry := range i.documents {
		score := 0.0
		for _, term := range queryTerms {
			if tf := entry.terms[term]; tf > 0 {
				idf := math.Log(1 + float64(len(i.documents))/float64(i.frequency[term]))
				score += idf * (1 + math.Log(tf))
			}
		}
		if score > 0 {
			hits = append(hits, Hit{Document: entry.document, Score: score})
		}
	}
	sort.Slice(hits, func(a, b int) bool {
		if hits[a].Score != hits[b].Score {
			return hits[a].Score > hits[b].Score
		}
		if authority(hits[a].Document.Category) != authority(hits[b].Document.Category) {
			return authority(hits[a].Document.Category) > authority(hits[b].Document.Category)
		}
		if date(hits[a].Document) != date(hits[b].Document) {
			return date(hits[a].Document) > date(hits[b].Document)
		}
		return hits[a].Document.ID < hits[b].Document.ID
	})
	// Prefer a policy among similarly relevant candidates, without promoting a
	// weak policy match over a much more relevant FAQ/how-to.
	if len(hits) > 0 {
		for n := 1; n < len(hits) && hits[n].Score >= 0.8*hits[0].Score; n++ {
			if authority(hits[n].Document.Category) > authority(hits[0].Document.Category) {
				primary := hits[n]
				copy(hits[1:n+1], hits[:n])
				hits[0] = primary
				break
			}
		}
	}
	if len(hits) > limit {
		hits = hits[:limit]
	}
	for n := range hits {
		hits[n].Document.Tags = append([]string(nil), hits[n].Document.Tags...)
		if hits[n].Document.Date != nil {
			value := *hits[n].Document.Date
			hits[n].Document.Date = &value
		}
	}
	return hits
}

func authority(category string) int {
	switch category {
	case "policy":
		return 2
	case "faq", "howto":
		return 1
	default:
		return 0
	}
}

func date(doc Document) string {
	if doc.Date == nil {
		return ""
	}
	return *doc.Date
}

func archived(doc Document) bool {
	for _, tag := range doc.Tags {
		switch strings.ToLower(tag) {
		case "archive", "archived", "legacy", "superseded":
			return true
		}
	}
	title := strings.ToLower(doc.Title)
	return strings.Contains(title, "(legacy)") || strings.Contains(title, "(archive)") || strings.Contains(title, " archive)") || strings.Contains(title, "(superseded)")
}

func tokenize(text string) []string {
	words := strings.FieldsFunc(strings.ToLower(text), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	terms := make([]string, 0, len(words))
	for _, word := range words {
		if strings.Contains(" a an and are as at be been but by can could do does for from go how i if in is it me my of on or our so some that the their there these they this to was we what when where which who why will with would you your ", " "+word+" ") {
			continue
		}
		// Conservative English inflections; this is not a semantic language model.
		if len(word) > 4 && strings.HasSuffix(word, "ies") {
			word = strings.TrimSuffix(word, "ies") + "y"
		} else if len(word) > 3 && strings.HasSuffix(word, "s") && !strings.HasSuffix(word, "ss") {
			word = strings.TrimSuffix(word, "s")
		}
		terms = append(terms, word)
	}
	return terms
}
