package agent

import (
	"strings"
	"testing"
)

func TestTitleFromCutsBetweenWords(t *testing.T) {
	for request, want := range map[string]string{
		"Fix the label for more than one item":                                        "Fix the label for more than one item",
		"  explain\n\tthis project. ":                                                 "explain this project",
		"Please look at why the checkout page shows the wrong total after a discount": "Please look at why the checkout page shows the …",
		strings.Repeat("a", 90):                                                       strings.Repeat("a", 60),
		"":                                                                            "",
	} {
		if got := titleFrom(request); got != want {
			t.Errorf("titleFrom(%q) = %q, want %q", request, got, want)
		}
	}
}
