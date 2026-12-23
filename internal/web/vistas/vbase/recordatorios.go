package vbase

import (
	"time"
)

// ReminderVM es el recordatorio de quien mira.
type ReminderVM struct {
	Base string
	At   time.Time // cero: no hay ninguno
}
