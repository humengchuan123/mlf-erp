package app

import (
	"strings"

	"github.com/google/uuid"
)

// canonicalID normalizes a UUID when possible and otherwise returns the
// trimmed input so repository error mapping can report invalid input.
func canonicalID(raw string) string {
	trimmed := strings.TrimSpace(raw)
	parsed, err := uuid.Parse(trimmed)
	if err != nil {
		return trimmed
	}
	return parsed.String()
}

func canonicalIDs(raw []string) []string {
	result := make([]string, 0, len(raw))
	for _, id := range raw {
		result = append(result, canonicalID(id))
	}
	return result
}
