package web_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/store"
)

// Con revisión exigida no se ofrece lo que «Unir» negaría: ni el botón ni la entrada en «por revisar».
func TestRevisionExigidaNoOfreceUnir(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ana := e.cookie
	ctx := context.Background()
	w := e.postForm(t, "/equipo/jig/propuestas", url.Values{"titulo": {"zzguia"}, "descripcion": {""}, "modo": {"archivo"}, "ruta": {"docs/guia.md", "", ""}, "contenido": {"# Guía\n", "", ""}})
	if w.Code != http.StatusSeeOther {
		t.Fatalf("crear: %d", w.Code)
	}
	beto, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "beto", DisplayName: "beto"})
	if err != nil {
		t.Fatal(err)
	}
	org, err := e.q.GetOrgBySlug(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: beto.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool(t).Exec(ctx, `INSERT INTO project_rules (project_id, require_review) SELECT project_id, true FROM proposals`); err != nil {
		t.Fatal(err)
	}

	ofrece := func() bool {
		t.Helper()
		w := e.get(t, "/equipo/jig/propuestas/1")
		if w.Code != http.StatusOK {
			t.Fatalf("la propuesta: %d", w.Code)
		}
		return strings.Contains(w.Body.String(), `id="prop-unir"`)
	}
	porRevisar := func() bool {
		t.Helper()
		w := e.get(t, "/propuestas")
		if w.Code != http.StatusOK {
			t.Fatalf("/propuestas: %d", w.Code)
		}
		return strings.Contains(w.Body.String(), "zzguia")
	}

	e.cookie = ana
	if ofrece() {
		t.Error("quien propuso ve «Unir»")
	}
	e.sessionFor(t, beto.ID)
	if !ofrece() || !porRevisar() {
		t.Error("quien no puso nada no puede unirla")
	}
	// Haber puesto algo en ella lo deja fuera, aunque no la propusiera.
	if _, err := e.pool(t).Exec(ctx, `UPDATE proposals SET contributors = ARRAY['user:' || $1::text]`, beto.ID.String()); err != nil {
		t.Fatal(err)
	}
	if ofrece() {
		t.Error("quien la editó ve «Unir»")
	}
	if porRevisar() {
		t.Error("quien la editó la tiene por revisar")
	}
}
