package web_test

import (
	"context"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/store"
)

// `?agentes=ocultar` quita las cuentas de agentes de las listas de personas y los autores agentes de las discusiones, y el chip
// «Ocultar agentes» es un botón conmutador que dice su estado y conserva el resto de filtros.
func TestFiltroSinAgentes(t *testing.T) {
	e, _, p := discEnv(t)
	ctx := context.Background()
	ana, _ := e.q.GetUserByHandle(ctx, "ana")
	if _, err := e.q.CreateAgent(ctx, store.CreateAgentParams{Handle: "robotito", DisplayName: "Robotito", ResponsibleUserID: &ana.ID, Bio: "hace migraciones"}); err != nil {
		t.Fatal(err)
	}
	bot, _ := e.q.GetUserByHandle(ctx, "robotito")
	if _, err := e.pool(t).Exec(ctx, `UPDATE users SET agent_public = true WHERE id = $1`, bot.ID); err != nil {
		t.Fatal(err)
	}

	// Discusiones: la segunda es del agente.
	openDisc(t, e, "ideas", "Idea de una persona", "Texto.", nil)
	openDisc(t, e, "ideas", "Idea del agente", "Texto.", nil)
	if _, err := e.pool(t).Exec(ctx, `UPDATE discussions SET author_id = $1, author_name = 'robotito' WHERE project_id = $2 AND number = 2`, bot.ID, p.ID); err != nil {
		t.Fatal(err)
	}
	b := expect(t, e.get(t, "/equipo/jig/discusiones"), 200, "Idea de una persona", "Idea del agente", "Ocultar agentes", `aria-pressed="false"`, `name="agentes" value="ocultar"`)
	if strings.Contains(b, `aria-pressed="true"`) {
		t.Errorf("sin el parámetro el chip no está pulsado")
	}
	b = expect(t, e.get(t, "/equipo/jig/discusiones?agentes=ocultar&estado=abierta"), 200, "Idea de una persona", "Ocultar agentes", `aria-pressed="true"`, `name="estado" value="abierta"`)
	if strings.Contains(b, "Idea del agente") {
		t.Errorf("con agentes=ocultar no sale la discusión de un agente")
	}
	if !strings.Contains(b, "agentes=ocultar") {
		t.Errorf("los enlaces de la lista conservan el filtro")
	}

	// Búsqueda de personas.
	if b := expect(t, e.get(t, "/buscar?tipo=personas&q=robotito"), 200, "Ocultar agentes"); !strings.Contains(b, `href="/u/robotito"`) {
		t.Errorf("el agente público aparece en la búsqueda: %.300s", b)
	}
	if b := expect(t, e.get(t, "/buscar?tipo=personas&q=robotito&agentes=ocultar"), 200, "Ocultar agentes", `aria-pressed="true"`); strings.Contains(b, `href="/u/robotito"`) {
		t.Errorf("con agentes=ocultar la búsqueda de personas no trae agentes")
	}

	// Seguidos de una persona.
	expect(t, e.cpost(t, "/u/robotito/seguir", url.Values{"accion": {"seguir"}}), 303)
	if b := expect(t, e.get(t, "/u/ana?pestana=siguiendo"), 200, "Siguiendo", "Ocultar agentes"); !strings.Contains(b, `href="/u/robotito"`) {
		t.Errorf("ana sigue al agente: %.300s", b)
	}
	if b := expect(t, e.get(t, "/u/ana?pestana=siguiendo&agentes=ocultar"), 200, `aria-pressed="true"`, `name="pestana" value="siguiendo"`); strings.Contains(b, `href="/u/robotito"`) {
		t.Errorf("con agentes=ocultar no salen los agentes seguidos")
	}
}
