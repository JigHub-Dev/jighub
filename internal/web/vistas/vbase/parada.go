package vbase

import (
	"context"

	"jighub/internal/textos"
)

// swarmHaltVM es el estado de parada que enseña la pantalla Enjambre.
type SwarmHaltVM struct {
	Unread bool // no se pudo saber si está parado
	Halted bool
	Reason string
	By     string
	Since  string
}

// Note dice desde cuándo, quién y por qué.
func (h SwarmHaltVM) Note(ctx context.Context) string {
	note := textos.EnjambreParteDesdeCuando.T(ctx, h.Since)
	if h.By != "" {
		note += textos.EnjambrePartePorQuien.T(ctx, h.By)
	}
	note += "."
	if h.Reason != "" {
		note += " " + textos.EnjambreParteConMotivo.T(ctx, h.Reason)
	}
	return note
}
