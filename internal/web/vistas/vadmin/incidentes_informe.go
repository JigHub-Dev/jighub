package vadmin

import (
	"time"
)

// IncidentWeek es una fila de «Por semana».
type IncidentWeek struct {
	From              time.Time
	Opened, Recovered int
	Red, MeanRecovery string // "" si no hubo
}
