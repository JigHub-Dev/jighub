package releases_test

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/dbtest"
	"jighub/internal/papelera"
	"jighub/internal/releases"
	"jighub/internal/store"
	"jighub/internal/trunks"
)

// El adjunto que quita o sustituye un agente y el borrador que borra van a la papelera, con sus archivos; eliminarlos para
// siempre es de personas.
func TestLoQueQuitaUnAgenteVaALaPapelera(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	org, _ := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	p, _ := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "app", Name: "app", JigdProject: "app", Visibility: "private"})
	cp := conv.Project{ID: p.ID, OrgID: org.ID, OrgSlug: "equipo", Slug: "app"}
	u, err := q.CreateUser(ctx, store.CreateUserParams{Handle: "marta", DisplayName: "marta"})
	if err != nil {
		t.Fatal(err)
	}
	if err := q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: org.ID, ProjectID: p.ID, UserID: &u.ID, Role: string(authz.RoleMaintainer)}); err != nil {
		t.Fatal(err)
	}
	person := trunks.Actor{Kind: "user", ID: &u.ID, Name: "marta", ResponsibleID: &u.ID}
	agent := trunks.Actor{Kind: "agent", ID: &u.ID, Name: "robot", ResponsibleID: &u.ID}
	svc := releases.New(q, fakeJig{}, trunks.New(q, &markJig{}), nil, t.TempDir())
	svc.Pool = pool
	scope := papelera.Scope{Org: org.ID, Project: p.ID}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	draft, err := svc.Create(ctx, p, cp, person, 8, releases.Input{Tag: "v1.0", Tx: 3})
	must(err)
	content := func(name string) string {
		t.Helper()
		f, _, err := svc.OpenAttachment(ctx, draft, name)
		must(err)
		defer func() { _ = f.Close() }()
		b, err := io.ReadAll(f)
		must(err)
		return string(b)
	}
	entry := func(name string) papelera.Entry {
		t.Helper()
		list, err := papelera.List(ctx, pool, scope)
		must(err)
		for _, e := range list {
			if e.Name == name {
				return e
			}
		}
		t.Fatalf("no está en la papelera %q: %+v", name, list)
		return papelera.Entry{}
	}

	att, err := svc.AddAttachment(ctx, p, draft, person, "app.bin", strings.NewReader("primero"))
	must(err)

	// Sustituir: el viejo queda en la papelera y no vuelve encima del nuevo.
	_, err = svc.ReplaceAttachment(ctx, p, draft, agent, "app.bin", strings.NewReader("segundo"))
	must(err)
	old := entry("v1.0: app.bin")
	if got := content("app.bin"); got != "segundo" {
		t.Fatalf("contenido: %q", got)
	}
	if err := svc.RestoreRemoved(ctx, p, person, old.ID); !errors.Is(err, papelera.ErrTaken) {
		t.Fatalf("restaurar encima: %v", err)
	}
	// La persona quita el nuevo (para siempre) y el viejo vuelve.
	now, err := svc.AttachmentNamed(ctx, draft, "app.bin")
	must(err)
	must(svc.DeleteAttachment(ctx, p, person, draft, now.ID))
	must(svc.RestoreRemoved(ctx, p, agent, old.ID))
	if got := content("app.bin"); got != "primero" {
		t.Fatalf("restaurado: %q", got)
	}

	// Quitar el adjunto y borrar el borrador, y que los dos vuelvan.
	must(svc.DeleteAttachment(ctx, p, agent, draft, att.ID))
	must(svc.RestoreRemoved(ctx, p, agent, entry("v1.0: app.bin").ID))
	must(svc.DeleteDraft(ctx, p, agent, "v1.0"))
	if _, err := svc.Get(ctx, p.ID, "v1.0"); !errors.Is(err, releases.ErrNotFound) {
		t.Fatalf("borrador: %v", err)
	}
	gone := entry("v1.0")
	if err := svc.PurgeRemoved(ctx, p, authz.Actor{ID: u.ID, Kind: "agent"}, gone.ID); !errors.Is(err, papelera.ErrPeople) {
		t.Fatalf("un agente elimina: %v", err)
	}
	must(svc.RestoreRemoved(ctx, p, agent, gone.ID))
	if got := content("app.bin"); got != "primero" {
		t.Fatalf("borrador restaurado: %q", got)
	}

	// La persona sí elimina para siempre.
	must(svc.DeleteDraft(ctx, p, agent, "v1.0"))
	must(svc.PurgeRemoved(ctx, p, authz.Actor{ID: u.ID, Kind: "user"}, entry("v1.0").ID))
	list, err := papelera.List(ctx, pool, scope)
	must(err)
	if len(list) != 0 {
		t.Fatalf("queda: %+v", list)
	}
}
