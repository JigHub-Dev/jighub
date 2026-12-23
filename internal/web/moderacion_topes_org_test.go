package web_test

import (
	"context"
	"net/http"
	"net/url"
	"testing"

	"jighub/internal/store"
)

// El tope de la organización viene apagado, lo pone solo una persona que la dirige, cuenta lo abierto en todos sus proyectos
// además del de cada uno, y al chocar dice que es el de la organización. Lo que pasa a privado deja de contar.
func TestTopesDeAbiertosDeLaOrganizacion(t *testing.T) {
	m := newModEnv(t)
	ctx := context.Background()
	org, err := m.q.GetOrgBySlug(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	second, err := m.q.CreateProject(ctx, store.CreateProjectParams{OrgID: org.ID, Slug: "otro", Name: "Otro", JigdProject: "otro", Visibility: "public"})
	if err != nil {
		t.Fatal(err)
	}
	issue := func(who *env, project, title string, code int, has ...string) {
		t.Helper()
		expect(t, who.cpost(t, "/equipo/"+project+"/issues", url.Values{"titulo": {title}, "body": {"cuerpo"}}), code, has...)
	}
	to := "/orgs/equipo/moderacion/topes"
	caps := url.Values{"issues": {"1"}, "discusiones": {""}, "propuestas": {""}}

	if w := m.other.cpost(t, to, caps); w.Code == http.StatusSeeOther {
		t.Errorf("quien no dirige la organización no pone topes: %d", w.Code)
	}
	expect(t, m.agent.cpost(t, to, caps), http.StatusForbidden)
	issue(m.other, "jig", "sin tope todavía", http.StatusSeeOther)
	expect(t, m.owner.cpost(t, to, caps), http.StatusSeeOther)

	issue(m.other, "otro", "dos", http.StatusConflict, "La organización de este proyecto")
	issue(m.owner, "jig", "quien tiene rol no tiene tope", http.StatusSeeOther)
	issue(m.owner, "otro", "tampoco aquí", http.StatusSeeOther)

	// Cerrado el del primer proyecto, cabe en el segundo; y reabrirlo con el sitio ocupado no se deja.
	expect(t, m.other.cpost(t, "/equipo/jig/issues/1/estado", url.Values{"accion": {"cerrar"}}), http.StatusSeeOther)
	issue(m.other, "otro", "dos", http.StatusSeeOther)
	expect(t, m.other.cpost(t, "/equipo/jig/issues/1/estado", url.Values{"accion": {"reabrir"}}), http.StatusConflict, "Llegaste al tope de abiertos")

	// Lo de un proyecto que pasa a privado ya no cuenta: quien es de fuera no podría ni cerrarlo.
	if _, err := m.pool(t).Exec(ctx, `UPDATE projects SET visibility='private' WHERE id=$1`, second.ID); err != nil {
		t.Fatal(err)
	}
	issue(m.other, "jig", "tres", http.StatusSeeOther)

	// Vaciar el formulario quita los topes.
	expect(t, m.owner.cpost(t, to, url.Values{}), http.StatusSeeOther)
	issue(m.other, "jig", "cuatro", http.StatusSeeOther)
}
