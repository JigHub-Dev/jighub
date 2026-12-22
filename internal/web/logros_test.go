package web_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"jighub/internal/store"
)

// Las insignias de logros: una fila de hechos en el perfil y una página pública con la regla de cada una.
func TestInsigniasDeLogros(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.login(t) // ana, dueña de la organización
	ana := mustUser(t, e, "ana")
	org, _ := e.q.GetOrgBySlug(ctx, "equipo")
	p, _ := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if _, err := e.pool(t).Exec(ctx, `UPDATE projects SET visibility='public' WHERE id=$1`, p.ID); err != nil {
		t.Fatal(err)
	}
	// Un proyecto de otra organización, donde ana no es dueña: ahí sí aporta.
	otra, err := e.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "otra", Name: "Otra"})
	if err != nil {
		t.Fatal(err)
	}
	ajeno, err := e.q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: otra.ID, Slug: "ajeno", Name: "ajeno", JigdProject: "ajeno", Visibility: "public"})
	if err != nil {
		t.Fatal(err)
	}
	landAt(t, e, p, 10, "ana", "", "propio", 3*time.Hour)
	anon := &env{h: e.h, q: e.q}

	// Solo con lands en lo propio: queda la antigüedad y nada de «aporta a ajenos».
	// En el perfil la antigüedad es «Se unió en», sin repetirla como insignia.
	b := expect(t, anon.get(t, "/u/ana"), 200, "Se unió en")
	if strings.Contains(b, "Cuenta desde") || strings.Contains(b, "Aporta a proyectos ajenos") {
		t.Errorf("lo propio no cuenta como aporte: %.500s", b)
	}
	// Con un land que sigue en un proyecto ajeno aparece, con el hecho concreto.
	landAt(t, e, ajeno, 1, "ana", "", "otra", 2*time.Hour)
	expect(t, anon.get(t, "/u/ana"), 200, "Aporta a proyectos ajenos", "1 land sigue en 1 proyecto que no son suyos")
	// Si el proyecto ajeno no es visible para quien mira, no cuenta para él.
	if _, err := e.pool(t).Exec(ctx, `UPDATE projects SET visibility='private' WHERE id=$1`, ajeno.ID); err != nil {
		t.Fatal(err)
	}
	if b := body(anon.get(t, "/u/ana")); strings.Contains(b, "Aporta a proyectos ajenos") {
		t.Errorf("un proyecto que no se ve no suma: %.400s", b)
	}
	// El agente tiene su propia fila (sin «Responde por agentes»).
	robot, _ := e.q.CreateAgent(ctx, store.CreateAgentParams{Handle: "robot", DisplayName: "robot", ResponsibleUserID: &ana.ID})
	if _, err := e.pool(t).Exec(ctx, `UPDATE users SET agent_public = true WHERE id = $1`, robot.ID); err != nil {
		t.Fatal(err)
	}
	b = expect(t, anon.get(t, "/u/robot"), 200, "Se unió en")
	if strings.Contains(b, "Responde por agentes") {
		t.Error("un agente no responde por agentes")
	}

	// La página de reglas sale de la definición: cada insignia con su regla, sin sesión.
	b = expect(t, anon.get(t, "/insignias"), 200, "Qué significa cada insignia", "Aporta a proyectos ajenos", "Sin revertidos", "Verde sostenido", "Propuestas unidas", "Responde por agentes", "Cuenta desde", "No hay niveles, puntos ni ranking")
	// Solo la lista de reglas: el armazón trae sus propias <dt> (la ayuda de teclado).
	_, rules, _ := strings.Cut(b, `class="logros-reglas"`)
	rules, _, _ = strings.Cut(rules, "</dl>")
	if strings.Count(rules, "<dt>") != 6 {
		t.Errorf("seis insignias definidas: %.600s", rules)
	}
	// Y la ayuda la enlaza.
	expect(t, anon.get(t, "/ayuda/insignias"), 200, "Insignias de logros", `href="/insignias"`)
}
