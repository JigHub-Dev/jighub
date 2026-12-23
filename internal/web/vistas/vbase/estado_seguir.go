package vbase

import (
	"jighub/internal/estado"
)

const (
	StatusFeedPath    = StatusPath + "/incidentes.atom"
	StatusMailPath    = StatusPath + "/correo"
	StatusConfirmPath = estado.ConfirmPath
	StatusUnsubPath   = estado.UnsubscribePath

	StatusAsksPerIP      = 5  // por hora
	StatusAsksPerAddress = 3  // por día
	StatusAsksPerHour    = 30 // entre todas
)
