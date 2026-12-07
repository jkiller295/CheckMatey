package handlers

import "testing"

func TestListSlug(t *testing.T) {
	tests := map[string]string{
		"Weekly Groceries":      "weekly-groceries",
		"  Cà phê & bánh mì!  ": "cà-phê-bánh-mì",
		"A/B (special)":         "a-b-special",
		"!!!":                   "list",
	}
	for input, want := range tests {
		if got := ListSlug(input); got != want {
			t.Errorf("ListSlug(%q) = %q, want %q", input, got, want)
		}
	}
}
