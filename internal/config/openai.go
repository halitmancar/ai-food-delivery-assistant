package config

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/joho/godotenv"
)

const DefaultOpenAIModel = "gpt-6-luna"

// OpenAI holds credentials separately from the offline cart configuration.
type OpenAI struct {
	APIKey string
	Model  string
}

// LoadOpenAI reads environment variables with defaults from .env in the working directory.
func LoadOpenAI() (OpenAI, error) {
	return loadOpenAI(".env")
}

func loadOpenAI(path string) (OpenAI, error) {
	values, err := godotenv.Read(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		// Parser errors can include source text containing credentials.
		return OpenAI{}, fmt.Errorf("cannot read .env; check file permissions and NAME=value syntax")
	}
	lookup := func(name string) string {
		if value, exists := os.LookupEnv(name); exists {
			return strings.TrimSpace(value)
		}
		return strings.TrimSpace(values[name])
	}
	apiKey := lookup("OPENAI_API_KEY")
	if apiKey == "" {
		return OpenAI{}, fmt.Errorf("OPENAI_API_KEY must be set for OpenAI requests")
	}
	model := lookup("OPENAI_MODEL")
	if model == "" {
		model = DefaultOpenAIModel
	}
	return OpenAI{APIKey: apiKey, Model: model}, nil
}
