package vbase

import (
	"time"
)

// FactVM es un renglón: qué pasó, quién fue y, si fue un agente, quién responde por él.
type FactVM struct {
	Title       string
	Actor       string
	Agent       bool
	Responsible string
	At          time.Time
}
