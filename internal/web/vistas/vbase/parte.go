package vbase

import (
	"jighub/internal/parte"
	"jighub/internal/vistazo"
	"net/url"
)

// SwarmReportVM es el dato de la página del parte.
type SwarmReportVM struct {
	Page
	R            parte.Report
	All          bool   // el de todos los proyectos
	Base         string // la dirección de esta pantalla, sin consulta
	Since, Hours string // lo pedido
	Error        string // el periodo estaba mal: se enseña el de siempre
	NoMark       bool   // el informe de un agente no se marca como visto
}

// Download es la dirección del mismo parte en Markdown, con el periodo pedido.
func (vm SwarmReportVM) Download() string {
	q := url.Values{}
	if vm.Error == "" && vm.Since != "" {
		q.Set("desde", vm.Since)
	}
	if vm.Error == "" && vm.Hours != "" {
		q.Set("horas", vm.Hours)
	}
	if len(q) == 0 {
		return vm.Base + "/markdown"
	}
	return vm.Base + "/markdown?" + q.Encode()
}

// swarmReportPill es el color y el icono de la marca de cada clase.
func swarmReportPill(k vistazo.Kind) (kind, icon string) {
	switch k {
	case parte.Halted, parte.AgentStopped:
		return "accion", "circle-pause"
	case parte.QueueNeedsYou:
		return "accion", "clipboard-check"
	}
	return vistaPill(k)
}
