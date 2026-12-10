// Package-level policy constants. They live in the domain because both the
// assembler (which renders them to the model) and the ticks (which enforce
// them) must agree on the same numbers.
package domain

import "time"

const (
	// MaxProactivePerDay is the hard daily ceiling for proactive messages.
	// At the ceiling the tick must not call the model at all.
	MaxProactivePerDay = 5

	// ProactiveWindowStartHour and ProactiveWindowEndHour bound the local
	// hours when the agent may start a conversation. The window is half-open:
	// 08:00 is allowed, 23:00 is not.
	ProactiveWindowStartHour = 8
	ProactiveWindowEndHour   = 23

	// InitiativeExpiry is how long an unanswered proactive message lives.
	// After this it expires and is never asked again.
	InitiativeExpiry = 24 * time.Hour
)
