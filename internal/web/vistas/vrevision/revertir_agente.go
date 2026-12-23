package vrevision

import (
	"jighub/internal/parte"
	"jighub/internal/web/vistas/vbase"
)

// AgentRevertBatch es una tanda: el enlace a su vista previa y de qué @N a qué @N va.
type AgentRevertBatch struct {
	Href           string
	Count          int
	Newest, Oldest uint64
}

// AgentRevertProject es lo de un proyecto.
type AgentRevertProject struct {
	parte.StandingProject
	Parts []AgentRevertBatch
}

// AgentRevertVM es la página.
type AgentRevertVM struct {
	vbase.Page
	Form            vbase.SwarmReportVM
	Agent, Report   string
	Period          parte.Period
	Projects        []AgentRevertProject
	Closed, Omitted int
}
