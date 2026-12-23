package vrevision

import (
	"strconv"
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
func inboxWaitingMeta(w InboxWaiting) string {
	s := w.Project + " #" + strconv.Itoa(w.Number) + ", versión " + strconv.Itoa(w.Version) + ": se une cuando pase la verificación"
	if w.Agent != "" {
		s += ". La dejó pedida @" + w.Agent
	}
	return s
}
