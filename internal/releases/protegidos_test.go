package releases_test

import (
	"context"
	"io"
	"strings"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/dbtest"
	"jighub/internal/releases"
	"jighub/internal/store"
	"jighub/internal/trunks"
)

// hookFirst corre hook antes de la primera lectura: algo que pasa mientras el archivo está llegando.
type hookFirst struct {
	r    io.Reader
	hook func()
}

func (h *hookFirst) Read(p []byte) (int, error) {
	if h.hook != nil {
		h.hook()
		h.hook = nil
	}
	return h.r.Read(p)
}

// En una versión publicada con nombre protegido, el título, las notas y los adjuntos solo los cambia quien mantiene.
func TestProtectedRelease(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	org, _ := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	p, _ := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "app", Name: "app", JigdProject: "app", Visibility: "private"})
	cp := conv.Project{ID: p.ID, OrgID: org.ID, OrgSlug: "equipo", Slug: "app"}
	account := func(handle string, role authz.Role) trunks.Actor {
		u, err := q.CreateUser(ctx, store.CreateUserParams{Handle: handle, DisplayName: handle})
		if err != nil {
			t.Fatal(err)
		}
		if err := q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: org.ID, ProjectID: p.ID, UserID: &u.ID, Role: string(role)}); err != nil {
			t.Fatal(err)
		}
		return trunks.Actor{Kind: "user", ID: &u.ID, Name: handle, ResponsibleID: &u.ID}
	}
	maint, contrib := account("marta", authz.RoleMaintainer), account("mario", authz.RoleContributor)
	tr := trunks.New(q, &markJig{})
	svc := releases.New(q, fakeJig{}, tr, nil, t.TempDir())
	if _, err := tr.SaveProtected(ctx, p, maint, []string{"v*"}); err != nil {
		t.Fatal(err)
	}
	add := func(ctx context.Context, rel releases.Release, who trunks.Actor, name string, r io.Reader) (releases.Attachment, error) {
		return svc.AddAttachment(ctx, p, rel, who, name, r)
	}
	bin := func() io.Reader { return strings.NewReader("binario") }
	notes := "otras notas"

	// El borrador sigue siendo de quien puede hacer land.
	draft, err := svc.Create(ctx, p, cp, contrib, 8, releases.Input{Tag: "v1.0", Tx: 3})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Update(ctx, p, contrib, "v1.0", nil, &notes, nil); err != nil {
		t.Fatalf("notas del borrador: %v", err)
	}
	att, err := add(ctx, draft, contrib, "app.bin", bin())
	if err != nil {
		t.Fatalf("adjunto del borrador: %v", err)
	}
	rel, err := svc.Publish(ctx, p, cp, maint, "v1.0")
	if err != nil {
		t.Fatal(err)
	}

	forbidden := func(what string, err error) {
		t.Helper()
		if !releases.IsForbidden(err) {
			t.Errorf("%s: %v", what, err)
		}
	}
	_, err = svc.Update(ctx, p, contrib, "v1.0", nil, &notes, nil)
	forbidden("notas", err)
	_, err = add(ctx, rel, contrib, "otro.bin", bin())
	forbidden("subir", err)
	// Quien llama puede traer la versión leída cuando aún era borrador.
	_, err = add(ctx, draft, contrib, "otro.bin", bin())
	forbidden("subir con la versión vieja", err)
	forbidden("borrar", svc.DeleteAttachment(ctx, p, contrib, draft, att.ID))
	_, err = svc.ReplaceAttachment(ctx, p, rel, contrib, "app.bin", bin())
	forbidden("reemplazar", err)

	// Un token de quien mantiene sin project.settings no hereda la excepción.
	u, err := q.GetUser(ctx, *maint.ID)
	if err != nil {
		t.Fatal(err)
	}
	narrow := authz.ActorOf(u)
	narrow.Token = &authz.TokenScope{Permissions: map[authz.Action]bool{authz.ProjectRead: true, authz.ProjectLand: true}}
	withToken := authz.WithActor(ctx, func() authz.Actor { return narrow })
	forbidden("token corto", svc.DeleteAttachment(withToken, p, maint, rel, att.ID))

	// Una subida a medias cuando se publica no se guarda.
	draft2, err := svc.Create(ctx, p, cp, contrib, 8, releases.Input{Tag: "v2.0", Tx: 4})
	if err != nil {
		t.Fatal(err)
	}
	_, err = add(ctx, draft2, contrib, "tarde.bin", &hookFirst{r: bin(), hook: func() {
		if _, err := svc.Publish(ctx, p, cp, maint, "v2.0"); err != nil {
			t.Errorf("publicar a mitad: %v", err)
		}
	}})
	forbidden("subida a medias", err)
	if list, _ := svc.Attachments(ctx, draft2.ID); len(list) != 0 {
		t.Errorf("quedó el adjunto: %+v", list)
	}
	if list, _ := svc.Attachments(ctx, rel.ID); len(list) != 1 || list[0].ID != att.ID {
		t.Errorf("los adjuntos cambiaron: %+v", list)
	}

	// Quien mantiene sí: reemplazar es borrar y subir.
	if _, err := svc.Update(ctx, p, maint, "v1.0", nil, &notes, nil); err != nil {
		t.Errorf("notas, quien mantiene: %v", err)
	}
	if err := svc.DeleteAttachment(ctx, p, maint, rel, att.ID); err != nil {
		t.Errorf("borrar, quien mantiene: %v", err)
	}
	if _, err := add(ctx, rel, maint, "app.bin", bin()); err != nil {
		t.Errorf("subir, quien mantiene: %v", err)
	}
}
