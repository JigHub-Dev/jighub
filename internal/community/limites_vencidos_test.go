package community_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"jighub/internal/community"
	"jighub/internal/store"
)

func TestLimiteVencidoSeAvisaUnaVez(t *testing.T) {
	e := newEnv(t)
	var avisos []string
	e.svc.OnLimit = func(_ context.Context, p store.Project, who string, _ time.Time) {
		if p.ID != e.proj.ID {
			t.Fatalf("proyecto: %v", p.ID)
		}
		avisos = append(avisos, who)
	}
	poner := func() {
		t.Helper()
		if _, err := e.svc.SetLimit(e.ctx, e.proj, e.ana, community.LimitMembersOnly, "24h", 0, ""); err != nil {
			t.Fatal(err)
		}
	}
	vencer := func(hace string) {
		t.Helper()
		if _, err := e.pool.Exec(e.ctx, `UPDATE interaction_limits SET created_at = now() - interval '30 days', expires_at = now() - $1::text::interval
			WHERE lifted_at IS NULL AND expires_at > now()`, hace); err != nil {
			t.Fatal(err)
		}
	}
	pasar := func(quiero int) {
		t.Helper()
		n, err := e.svc.AnnounceExpiredLimits(e.ctx, 100)
		if err != nil || n != quiero {
			t.Fatalf("avisados %d (%v), quiero %d", n, err, quiero)
		}
	}

	poner()
	pasar(0) // sigue vigente
	vencer("1 minute")
	avisos = nil
	pasar(1)
	pasar(0)                                 // una sola vez
	if len(avisos) != 1 || avisos[0] != "" { // vacío: se quitó
		t.Fatalf("avisos: %q", avisos)
	}

	poner()
	vencer("1 minute")
	poner() // otro vigente: no se dice que se quitó
	pasar(0)

	if _, err := e.svc.LiftLimit(e.ctx, e.proj, e.ana); err != nil {
		t.Fatal(err)
	}
	pasar(0) // el quitado a mano ya se avisó al quitarlo
	poner()
	vencer("3 days")
	pasar(0) // viejo: ya no es noticia
}

// El límite de toda la organización se avisa al ponerlo, al quitarlo y al vencer, en los proyectos que se pueden escribir sin
// rol: los privados y los archivados no.
func TestLimiteDeOrganizacionSeAvisaEnSusProyectos(t *testing.T) {
	e := newEnv(t)
	var avisos []string
	e.svc.OnOrgLimit = func(_ context.Context, p store.Project, who string, _ time.Time) {
		if p.ID != e.proj.ID {
			t.Fatalf("proyecto que no debía: %s", p.Slug)
		}
		avisos = append(avisos, who)
	}
	if _, err := e.pool.Exec(e.ctx, `UPDATE projects SET visibility = 'public' WHERE id = $1`, e.proj.ID); err != nil {
		t.Fatal(err)
	}
	for slug, visibility := range map[string]string{"secreto": "private", "viejo": "public"} {
		p, err := store.New(e.pool).CreateProject(e.ctx, store.CreateProjectParams{OrgID: e.org.ID, Slug: slug, Name: slug, JigdProject: slug, Visibility: visibility})
		if err != nil {
			t.Fatal(err)
		}
		if slug == "viejo" {
			if _, err := e.pool.Exec(e.ctx, `UPDATE projects SET archived_at = now() WHERE id = $1`, p.ID); err != nil {
				t.Fatal(err)
			}
		}
	}
	poner := func() {
		t.Helper()
		if _, err := e.svc.SetOrgLimit(e.ctx, e.org.ID, e.ana, community.LimitMembersOnly, "24h", 0, ""); err != nil {
			t.Fatal(err)
		}
	}
	pasar := func(quiero int) {
		t.Helper()
		n, err := e.svc.AnnounceExpiredOrgLimits(e.ctx, 100)
		if err != nil || n != quiero {
			t.Fatalf("avisados %d (%v), quiero %d", n, err, quiero)
		}
	}

	poner()
	if had, err := e.svc.LiftOrgLimit(e.ctx, e.org.ID, e.ana); err != nil || !had {
		t.Fatalf("quitar: %v %v", had, err)
	}
	if had, err := e.svc.LiftOrgLimit(e.ctx, e.org.ID, e.ana); err != nil || had {
		t.Fatalf("sin límite no hay aviso: %v %v", had, err)
	}
	poner()
	pasar(0) // sigue vigente
	if _, err := e.pool.Exec(e.ctx, `UPDATE org_interaction_limits SET created_at = now() - interval '30 days', expires_at = now() - interval '1 minute'
		WHERE lifted_at IS NULL`); err != nil {
		t.Fatal(err)
	}
	pasar(1)
	pasar(0) // una sola vez
	want := []string{community.LimitMembersOnly, "", community.LimitMembersOnly, ""}
	if !slices.Equal(avisos, want) {
		t.Fatalf("avisos: %q, quiero %q", avisos, want)
	}
}

// Si no se pueden leer los proyectos, el vencimiento de un límite de organización queda por avisar en la siguiente pasada.
func TestLimiteDeOrganizacionVencidoSeReintenta(t *testing.T) {
	e := newEnv(t)
	avisos := 0
	e.svc.OnOrgLimit = func(_ context.Context, _ store.Project, _ string, _ time.Time) { avisos++ }
	sql := func(q string) {
		t.Helper()
		if _, err := e.pool.Exec(e.ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.svc.SetOrgLimit(e.ctx, e.org.ID, e.ana, community.LimitMembersOnly, "24h", 0, ""); err != nil {
		t.Fatal(err)
	}
	avisos = 0
	sql(`UPDATE org_interaction_limits SET created_at = now() - interval '30 days', expires_at = now() - interval '1 minute'`)
	sql(`ALTER TABLE projects RENAME TO projects_fuera`)
	n, err := e.svc.AnnounceExpiredOrgLimits(e.ctx, 100)
	if err == nil || n != 0 {
		t.Fatalf("con el fallo: avisados %d (%v)", n, err)
	}
	sql(`ALTER TABLE projects_fuera RENAME TO projects`)
	if n, err = e.svc.AnnounceExpiredOrgLimits(e.ctx, 100); err != nil || n != 1 || avisos != 1 {
		t.Fatalf("reintento: %d límites, %d proyectos (%v)", n, avisos, err)
	}
}
