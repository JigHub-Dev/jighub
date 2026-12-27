package vbase

import (
	"net/url"
	"time"
)

// AgentSignupHref es el formulario de alta de un agente con ese proyecto ya puesto.
func AgentSignupHref(ref ProjectRef) string {
	return "/ajustes/agentes?proyecto=" + url.QueryEscape(ref.Org.Slug+"/"+ref.Project.Slug) + "#ag-nuevo"
}

// AgentConnect es «Conectarlo» en la página de un agente (web/agente_alta.go). Ninguna orden lleva el token.
type AgentConnect struct {
	Project    string // «organización/proyecto»; vacío: no se sabe cuál
	Jig, Token string // órdenes para copiar
	Approve    string // dónde se aprueba `jig login`
	AccessHref string // se vino de Project y el agente no llega: dónde dárselo
	LastUsed   time.Time
	Unread     bool // no se pudo leer LastUsed
}
