// Package assembly builds the system prompt for a single activation.
//
// The order of sections is fixed and stable: identity and profile first,
// volatile conversation later, the mode instruction last. That stability is
// what lets the provider reuse the prefix across calls.
package assembly

import (
	"fmt"
	"strings"
)

// Trust marks where a section came from. Untrusted content can be quoted but
// can never become identity or instructions.
type Trust string

const (
	Trusted   Trust = "trusted"
	Untrusted Trust = "untrusted"
)

// Section is one block of the prompt.
type Section struct {
	Name   string
	Body   string
	Trust  Trust
	Budget int // approximate tokens
}

// charsPerToken is the usual rough ratio for prose.
const charsPerToken = 4

func (s Section) render() string {
	return fmt.Sprintf("<section name=%q trust=%q>\n%s\n</section>", s.Name, string(s.Trust), s.Body)
}

// fit truncates the body to the section budget. When keepTail is true the
// newest content survives (conversation drops its oldest turns); otherwise
// the beginning survives.
func (s Section) fit(keepTail bool) Section {
	limit := s.Budget * charsPerToken
	runes := []rune(s.Body)
	if s.Budget <= 0 || len(runes) <= limit {
		return s
	}

	const marker = "\n[…truncado]\n"
	if keepTail {
		s.Body = marker + string(runes[len(runes)-limit:])
	} else {
		s.Body = string(runes[:limit]) + marker
	}
	return s
}

// assemble renders sections in order, separated by blank lines.
func assemble(sections []Section) string {
	parts := make([]string, 0, len(sections))
	for _, s := range sections {
		parts = append(parts, s.render())
	}
	return strings.Join(parts, "\n\n")
}
