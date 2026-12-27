package vrevision

import (
	"context"
	"strconv"

	"jighub/internal/textos"
)

// InboxWaiting es una fila de «Se unirán solas».
type InboxWaiting struct {
	Project string // organización/proyecto
	Href    string
	Title   string
	Number  int
	Version int
	Agent   string // el agente que la pidió, si no fue la persona
}

// inboxWaitingMeta es la segunda línea de una fila: dónde está, qué versión se pidió y quién la dejó si no fue la persona.
func inboxWaitingMeta(ctx context.Context, w InboxWaiting) string {
	s := textos.AvisosEsperaFila.T(ctx, w.Project+" #"+strconv.Itoa(w.Number), w.Version)
	if w.Agent != "" {
		s += ". " + textos.AvisosEsperaPedida.T(ctx, w.Agent)
	}
	return s
}
