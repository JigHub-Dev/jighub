package accounts_test

import (
	"context"
	"slices"
	"testing"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/store"
)

// Ataque: la dueña de cualquier organización, hasta la suya personal, registra por nombre el proyecto de jig de otra para leer su
// código. Ni ser dueña ni mantenedora basta; solo la administración de la instalación.
func TestAtaqueRegistrarElNombreDeOtro(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	propia, err := e.svc.CreateOrg(ctx, e.caller(e.admin), "mia", "Mía", false)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.svc.AddMember(ctx, e.caller(e.admin), propia, e.outsider.Handle, authz.RoleOwner); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.AnswerOwnership(ctx, e.caller(e.outsider), propia, true); err != nil {
		t.Fatal(err)
	}
	intentos := []struct {
		quien store.User
		org   store.Organization
	}{{e.outsider, propia}, {e.owner, e.org}, {e.maint, e.org}}
	for _, i := range intentos {
		for _, vis := range []string{authz.VisPrivate, authz.VisPublic} {
			_, err := e.svc.CreateProject(ctx, e.caller(i.quien), i.org, "ajeno", "Ajeno", "", "ajeno", vis)
			wantKind(t, err, accounts.KindForbidden, "@"+i.quien.Handle+" registra un proyecto de jig ("+vis+")")
		}
	}
	if taken, err := e.q.ProjectNameTaken(ctx, "ajeno"); err != nil || taken {
		t.Fatalf("no debía quedar ninguna fila: %v %v", taken, err)
	}
	if _, err := e.svc.CreateProject(ctx, e.caller(e.admin), e.org, "ajeno", "Ajeno", "", "ajeno", authz.VisPrivate); err != nil {
		t.Fatalf("la administración sí registra: %v", err)
	}
}

// Ataque: ni la administración registra un nombre que ya tiene proyecto, ni el «cuenta.proyecto» de otra cuenta.
func TestAtaqueRegistrarLoQueYaTieneDueno(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	otra := e.otraOrg(t)
	for _, n := range []string{e.proj.JigdProject, e.org.Slug + ".sin-ficha", e.outsider.Handle + ".sin-ficha"} {
		_, err := e.svc.CreateProject(ctx, e.caller(e.admin), otra, "copia", "Copia", "", n, authz.VisPrivate)
		wantKind(t, err, accounts.KindConflict, "registrar "+n)
	}
	free, err := e.svc.Registrable(ctx, otra, []string{e.proj.JigdProject, e.org.Slug + ".sin-ficha", "libre", "nadie.libre", otra.Slug + ".suyo"})
	if want := []string{"libre", "nadie.libre", otra.Slug + ".suyo"}; err != nil || !slices.Equal(free, want) {
		t.Fatalf("libres: %v (%v), se esperaba %v", free, err, want)
	}
	if _, err := e.svc.CreateProject(ctx, e.caller(e.admin), otra, "libre", "Libre", "", "libre", authz.VisPrivate); err != nil {
		t.Fatalf("lo que no tiene dueño sí se registra: %v", err)
	}
	var who string
	if err := e.pool.QueryRow(ctx, `SELECT detail->>'proyecto_de_jig' FROM audit_events WHERE action = 'project.created' AND actor_id = $1 ORDER BY at DESC, id DESC LIMIT 1`, e.admin.ID).Scan(&who); err != nil || who != "libre" {
		t.Fatalf("la auditoría dice quién registró qué: %q %v", who, err)
	}
}
