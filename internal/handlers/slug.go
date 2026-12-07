package handlers

import (
	"strings"
	"unicode"
)

// ListSlug makes a readable URL segment without becoming part of lookup.
func ListSlug(name string) string {
	var slug strings.Builder
	pendingDash := false
	for _, r := range strings.ToLower(strings.TrimSpace(name)) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			if pendingDash && slug.Len() > 0 {
				slug.WriteByte('-')
			}
			slug.WriteRune(r)
			pendingDash = false
		} else {
			pendingDash = slug.Len() > 0
		}
	}
	if slug.Len() == 0 {
		return "list"
	}
	return slug.String()
}
