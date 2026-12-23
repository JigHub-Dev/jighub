package web_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/notify"
	"jighub/internal/store"
)

// Preguntas, atascados, parados, alertas del enjambre, topes y presupuestos llegan al teléfono, cada uno con su interruptor, abren la
// página donde se resuelven y nunca llevan lo que escribió un agente.
func TestTelefonoAvisaDelEnjambre(t *testing.T) {
	e, f := phoneEnv(t)
	ctx := context.Background()
	_, body := phoneBody(t, map[string][2]string{}, "a", false)
	e.register(t, body, http.StatusNoContent)
	ana := mustUser(t, e, "ana")
	p := phoneProject(t, e)
	if _, err := e.pl.Exec(ctx, `UPDATE push_devices SET show_text = true`); err != nil {
		t.Fatal(err)
	}
	notice := func(project *uuid.UUID, kind, subject, title, text, href string) {
		t.Helper()
		if _, err := e.q.InsertNotification(ctx, store.InsertNotificationParams{UserID: ana.ID, ProjectID: project, Kind: kind,
			Urgency: string(notify.Immediate), Subject: subject, Title: title, Body: text, Href: href, Detail: []byte(`{"por":"robot"}`)}); err != nil {
			t.Fatal(err)
		}
	}
	sent := func(want ...string) {
		t.Helper()
		before := len(f.sent)
		if n := e.flush(t); n != 1 || len(f.sent) != before+1 {
			t.Fatalf("no salió: %d %v", n, f.sent)
		}
		got := f.sent[before]
		for _, w := range want {
			if !strings.Contains(got, w) {
				t.Errorf("falta %q en %s", w, got)
			}
		}
		if strings.Contains(got, "SECRETO") {
			t.Errorf("salió texto del agente: %s", got)
		}
	}

	var q uuid.UUID
	if err := e.pl.QueryRow(ctx, `INSERT INTO agent_questions (project_id, agent, owner, question, blocked, fallback, expires_at)
		VALUES ($1, 'robot', $2, 'SECRETO pregunta', true, 'SECRETO defecto', now() + interval '1 hour') RETURNING id`, p.ID, ana.ID).Scan(&q); err != nil {
		t.Fatal(err)
	}
	ask := func() {
		notice(&p.ID, "pregunta", "pregunta "+q.String(), "robot pregunta: SECRETO pregunta", "SECRETO cuerpo", "/equipo/tel/preguntas#p-"+q.String())
	}
	ask()
	sent("robot pregunta (está parado)", "Vence el ", "respuesta por defecto", "/equipo/tel/preguntas?de_aviso=p-"+q.String()+"#p-"+q.String())
	if _, err := e.pl.Exec(ctx, `UPDATE agent_questions SET state = 'answered' WHERE id = $1`, q); err != nil {
		t.Fatal(err)
	}
	ask()
	if n := e.flush(t); n != 0 {
		t.Fatalf("una pregunta ya contestada no se avisa: %v", f.sent)
	}

	notice(&p.ID, "agente-atascado", "atascado robot", "equipo/tel: @robot dice que está atascado", "", "/equipo/tel/enjambre")
	sent("@robot dice que está atascado", `"u":"/equipo/tel/enjambre?de_aviso=1"`)
	notice(&p.ID, "parado", "parado:jig-01", "robot lleva más de 30 min sin actividad en jig-01", "Tarea: SECRETO tarea.", "/equipo/tel/enjambre")
	sent("robot lleva más de 30 min sin actividad en jig-01", `"u":"/equipo/tel/enjambre?de_aviso=1"`)
	notice(&p.ID, "enjambre-atascado", "atasco:1", "No entra nada desde hace 2 h", "Mira la cola de land.", "/equipo/tel/cola")
	sent("No entra nada desde hace 2 h", `"u":"/equipo/tel/cola?de_aviso=1"`)
	notice(nil, "tope-agente", "robot", "robot se puso en pausa", "Motivo: SECRETO.", "/ajustes/agentes/robot")
	sent("robot se puso en pausa", `"u":"/ajustes/agentes/robot?de_aviso=1"`)
	notice(nil, "presupuesto", "equipo/tel", "Presupuesto de tokens de equipo/tel: frenado", "Lo levanta una persona.", "/equipo/tel/gasto")
	sent("frenado", "Lo levanta una persona.", `"u":"/equipo/tel/gasto?de_aviso=1"`)

	var device uuid.UUID
	if err := e.pl.QueryRow(ctx, `SELECT id FROM push_devices`).Scan(&device); err != nil {
		t.Fatal(err)
	}
	e.cpost(t, "/ajustes/telefono/"+device.String(), url.Values{"preguntas": {"1"}, "texto": {"1"}})
	var questions, stuck, stall, limits, idle bool
	if err := e.pl.QueryRow(ctx, `SELECT questions, agent_stuck, swarm_stall, limits, agent_idle FROM push_devices`).Scan(&questions, &stuck, &stall, &limits, &idle); err != nil {
		t.Fatal(err)
	}
	if !questions || stuck || stall || limits || idle {
		t.Fatalf("preferencias: %v %v %v %v %v", questions, stuck, stall, limits, idle)
	}
	before := len(f.sent)
	notice(&p.ID, "agente-atascado", "atascado otro", "equipo/tel: @otro dice que está atascado", "", "/equipo/tel/enjambre")
	notice(&p.ID, "enjambre-atascado", "atasco:2", "El tronco lleva en rojo 1 h", "", "/equipo/tel/verificacion")
	notice(&p.ID, "parado", "parado:jig-02", "otro lleva más de 30 min sin actividad en jig-02", "", "/equipo/tel/enjambre")
	notice(nil, "tope-agente", "otro", "otro está parado por un tope", "", "/ajustes/agentes/otro")
	if n := e.flush(t); n != 0 || len(f.sent) != before {
		t.Fatalf("con sus interruptores apagados: %v", f.sent)
	}
}
