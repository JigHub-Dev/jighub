package mcpsrv

import (
	"context"
	"strings"
)

// En qué vas (docs/diseno/AVANCE-DE-AGENTES.md): la línea viaja con wait_for y con queue_update renew, sin herramienta aparte.

// sayProgress manda la línea que acompaña a una espera; sin línea ni atasco no manda nada. Devuelve lo que hay que decir si no
// se guardó: la espera sigue igual.
func (s *session) sayProgress(ctx context.Context, project, agent, doing string, stuck bool) string {
	if strings.TrimSpace(doing) == "" && !stuck {
		return ""
	}
	// wait_for está anotada de solo lectura: en una conexión de solo lectura no escribe nada.
	if s.readOnly {
		return "Tu línea no se mandó: esta conexión es de solo lectura."
	}
	base, err := projectPath(project)
	if err != nil {
		return ""
	}
	if err := s.post(ctx, base+"/swarm/progress", map[string]any{"agent": agent, "doing": doing, "stuck": stuck}, nil); err != nil {
		return "No se guardó tu línea: " + err.Error()
	}
	return ""
}

// saidOut es lo que un agente dice de sí: texto suyo.
type saidOut struct {
	Agent string `json:"agent"`
	Doing string `json:"doing"`
	Stuck bool   `json:"stuck"`
}

func (x saidOut) text(t *text) string {
	doing := t.inline(x.Doing, 200)
	switch {
	case x.Stuck && doing != "":
		return "dice que está atascado: «" + doing + "»"
	case x.Stuck:
		return "dice que está atascado"
	}
	return "dice: «" + doing + "»"
}
