package vbase

import (
	"jighub/internal/issues"
)

// IssueLiveVM es el panel vivo de la ficha de un issue: qué carpeta lo trabaja, los últimos lands de sus agentes, lo que espera
// @verde y los reparos abiertos. Es un fragmento que la ficha vuelve a pedir cada pocos segundos (livePoller, como Enjambre).
type IssueLiveVM struct {
	Base   string // /org/proyecto/issues/N
	Proj   string // /org/proyecto
	Number int
	Open   bool
	Poll   bool // la ficha lo sondea (issue abierto y quien mira es miembro conectado)
	Live   issues.Live
	Briefs []AgentBrief // el encargo de cada agente asignado, mientras nadie lo trabaja
}

// AgentBrief es el texto que se copia al encargo de un agente y lo que se avisa junto al botón.
type AgentBrief struct {
	Agent string
	issues.Encargo
	Outsider bool // quien abrió el issue no es miembro del proyecto
	// Written es el texto tal como está escrito, ya escapado y con lo invisible marcado. Solo si el encargo quitó algo.
	Written string
}
