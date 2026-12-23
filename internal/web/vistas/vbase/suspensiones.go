package vbase

import (
	"time"
)

// SuspensionRow es una cuenta suspendida.
type SuspensionRow struct {
	Handle, Reason string
	At             time.Time
}
