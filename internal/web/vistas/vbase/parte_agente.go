package vbase

import (
	"jighub/internal/parte"
)

// AgentReportVM es la página del informe de un agente. Form lleva el periodo pedido, como en el parte del enjambre.
type AgentReportVM struct {
	Page Page
	Form SwarmReportVM
	R    parte.AgentReport
	// Contain es la dirección de «contener», con el mismo periodo; vacía para quien no puede pararlo (contener.go).
	Contain string
	// Revert es la de «revertir lo suyo»; vacía si quien mira no puede revertir nada de lo que entró (revertir_agente.go).
	Revert string
}
