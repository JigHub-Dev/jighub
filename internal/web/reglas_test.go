package web_test

import (
	"context"
	"net/http"
	"net/url"
	"testing"

	"jighub/internal/authz"
)

func TestReglasDesdeLaWeb(t *testing.T) {
	e := newSubEnv(t) // ana, dueña de «equipo», con el proyecto «jig»
	ctx := context.Background()
	org, _ := e.q.GetOrgBySlug(ctx, "equipo")

	if _, err := e.pool(t).Exec(ctx, `UPDATE projects SET visibility = 'public' WHERE org_id = $1`, org.ID); err != nil {
		t.Fatal(err)
	}

	expect(t, e.get(t, "/orgs/equipo/reglas"), 200, "Mínimos para todos los proyectos", "Lo que hoy no cumple", "Guardar las reglas")
	expect(t, e.cpost(t, "/orgs/equipo/reglas", url.Values{"visibilidad_maxima": {"internal"}, "revision": {"si"}, "dias": {"7"}}), http.StatusSeeOther)
	rules, err := e.q.GetOrgRules(ctx, org.ID)
	if err != nil || rules.MaxVisibility != authz.VisInternal || !rules.RequireReview || rules.MaxTokenDays == nil || *rules.MaxTokenDays != 7 {
		t.Fatalf("no se guardó: %+v %v", rules, err)
	}
	expect(t, e.cpost(t, "/orgs/equipo/reglas/revocar", url.Values{}), http.StatusSeeOther)
	// Lo que ya era público se lista con su enlace.
	expect(t, e.get(t, "/orgs/equipo/reglas"), 200, "Proyectos más abiertos que el tope", "/equipo/jig/ajustes")

	expect(t, e.get(t, "/equipo/jig/ajustes/reglas"), 200, "Lo que pide la organización", "Ya lo exige la organización", "Tokens de 7 días como mucho")
	expect(t, e.cpost(t, "/equipo/jig/ajustes/reglas", url.Values{"dias": {"30"}}), http.StatusSeeOther)
	var saved int
	if err := e.pool(t).QueryRow(ctx, `SELECT count(*) FROM project_rules`).Scan(&saved); err != nil || saved != 0 {
		t.Fatalf("un proyecto no pide más días que su organización: %d %v", saved, err)
	}

	// Con revisión exigida ni el dueño entra directo desde el editor.
	expect(t, e.get(t, "/equipo/jig/subir/"), 200, "se crea una propuesta")
	lands := e.toy.lands()
	e.upload(t, subForm("sin revisión no entra"), nil, subFile{"nuevo.txt", "hola\n"})
	if got := e.toy.lands(); got != lands {
		t.Fatalf("con revisión exigida no hay land: %d -> %d", lands, got)
	}
}
