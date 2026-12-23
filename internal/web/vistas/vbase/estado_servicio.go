package vbase

import (
	"jighub/internal/estado"
)

const (
	StatusPath      = "/estado-del-servicio"
	StatusAdminPath = "/admin/estado"
)

// ServiceStatusVM es la página pública.
type ServiceStatusVM struct {
	Page
	Snap estado.Snapshot
	Mail bool // se ofrece el aviso por correo (estado_seguir.go)
}

// ServiceStatusAdminVM es la pantalla de administración.
type ServiceStatusAdminVM struct {
	Page
	Public     bool
	Parts      []estado.Part
	Open, Past []estado.Incident
	Followers  int // direcciones apuntadas al aviso por correo; la lista no se enseña
}

// statusHeadline resume la foto: su color y la frase.
func statusHeadline(st estado.Snapshot) (kind, text string) {
	switch n := len(st.Open); {
	case n == 1:
		return "aviso", "Hay un incidente abierto"
	case n > 1:
		return "aviso", "Hay " + ItoaN(n) + " incidentes abiertos"
	}
	for _, p := range st.Parts {
		if !p.OK {
			return "peligro", "Algo no está respondiendo"
		}
	}
	return "ok", "Todo funciona"
}

// statusPart es cómo está una parte: no responde, responde con un incidente abierto o funciona.
func statusPart(p estado.Part, open []estado.Incident) (kind, text string) {
	if !p.OK {
		return "peligro", "No responde"
	}
	for _, in := range open {
		if in.Part == p.Key {
			return "aviso", "Con un incidente abierto"
		}
	}
	return "ok", "Funciona"
}
