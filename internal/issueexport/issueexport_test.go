package issueexport_test

import (
	"archive/zip"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/db"
	"jighub/internal/dbtest"
	"jighub/internal/issueexport"
	"jighub/internal/issuefile"
	"jighub/internal/issues"
	"jighub/internal/labels"
	"jighub/internal/store"
)

type env struct {
	q     *store.Queries
	svc   *issueexport.Service
	iss   *issues.Service
	conv  *conv.Service
	proj  store.Project
	cp    conv.Project
	ana   store.User // mantiene proj; no lee «secreto»
	leo   store.User // solo lee proj
	eva   store.User // mantiene proj y comenta
	queue []uuid.UUID
}

func setup(t *testing.T) *env {
	t.Helper()
	ctx := context.Background()
	pool := dbtest.Pool(t)
	q := store.New(db.Joined{Pool: pool})
	org, err := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	if err != nil {
		t.Fatal(err)
	}
	project := func(slug string) store.Project {
		p, err := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: slug, Name: slug, JigdProject: slug, Visibility: "private"})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	e := &env{q: q, proj: project("jighub")}
	project("secreto")
	user := func(handle, role string) store.User {
		u, err := q.CreateUser(ctx, store.CreateUserParams{Handle: handle, DisplayName: handle})
		if err != nil {
			t.Fatal(err)
		}
		if err := q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: org.ID, ProjectID: e.proj.ID, UserID: &u.ID, Role: role}); err != nil {
			t.Fatal(err)
		}
		return u
	}
	e.ana, e.leo, e.eva = user("ana", "maintainer"), user("leo", "reader"), user("eva", "maintainer")
	az := authz.New(q)
	e.conv = conv.New(pool, q)
	e.iss = issues.New(pool, q, e.conv, labels.New(q, e.conv))
	e.cp = conv.Project{ID: e.proj.ID, OrgID: org.ID, OrgSlug: "equipo", Slug: "jighub"}
	e.svc = &issueexport.Service{Pool: pool, Q: q, Authz: az, Conv: e.conv, Issues: e.iss, Audit: audit.New(q), Dir: t.TempDir(), BaseURL: "https://jighub.ejemplo",
		Enqueue: func(_ context.Context, id uuid.UUID) error { e.queue = append(e.queue, id); return nil }}
	return e
}

func (e *env) comment(t *testing.T, n int, u store.User, body string) uuid.UUID {
	t.Helper()
	c, err := e.conv.AddComment(context.Background(), issues.Subject(e.cp, n), conv.User(u.ID, u.Handle), conv.CommentInput{Body: body})
	if err != nil {
		t.Fatal(err)
	}
	return c.ID
}

func (e *env) export(t *testing.T) store.IssueExport {
	t.Helper()
	ctx := context.Background()
	row, err := e.svc.Request(ctx, e.proj, e.ana, false, "10.1.2.3")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Run(ctx, row.ID); err != nil {
		t.Fatal(err)
	}
	row, err = e.q.GetIssueExport(ctx, row.ID)
	if err != nil {
		t.Fatal(err)
	}
	return row
}

// entries descomprime el archivo de una exportación lista.
func (e *env) entries(t *testing.T, row store.IssueExport) map[string]string {
	t.Helper()
	f, _, err := e.svc.Open(context.Background(), e.proj, e.ana, row.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		t.Fatal(err)
	}
	zr, err := zip.NewReader(f, st.Size())
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, z := range zr.File {
		r, err := z.Open()
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(r)
		if err != nil {
			t.Fatal(err)
		}
		_ = r.Close()
		out[z.Name] = string(b)
	}
	return out
}

func TestLaExportacionLlevaSoloLoQueVeQuienLaPide(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	i, err := e.iss.Create(ctx, e.cp, conv.User(e.ana.ID, "ana"), issues.CreateInput{Title: "Falla al entrar", Body: "descripción visible"})
	if err != nil {
		t.Fatal(err)
	}
	gone := e.comment(t, i.Number, e.eva, "texto-borrado")
	if err := e.conv.DeleteComment(ctx, gone, conv.User(e.eva.ID, "eva")); err != nil {
		t.Fatal(err)
	}
	hidden := e.comment(t, i.Number, e.eva, "texto-oculto")
	if _, _, err := e.conv.HideComment(ctx, hidden, conv.User(e.ana.ID, "ana"), "fuera-de-tema"); err != nil {
		t.Fatal(err)
	}
	sub := issues.Subject(e.cp, i.Number)
	for kind, data := range map[string]map[string]any{
		"closed": {"reason": "resolved", "tx": 7, "project": "secreto", "correo": "no-sale@ejemplo.com"},
		"linked": {"rel": "relates", "target": "secreto#4"},
		"rara":   {"clase": "desconocida"},
	} {
		if err := e.conv.RecordEvent(ctx, sub, conv.User(e.ana.ID, "ana"), kind, data); err != nil {
			t.Fatal(err)
		}
	}

	row := e.export(t)
	if row.State != "ready" || row.Issues != 1 || row.Bytes == 0 {
		t.Fatalf("la fila: %+v", row)
	}
	files := e.entries(t, row)
	all := ""
	for _, s := range files {
		all += s
	}
	for _, out := range []string{"texto-borrado", "secreto", "no-sale@ejemplo.com", "10.1.2.3", "desconocida", e.ana.ID.String(), e.proj.ID.String()} {
		if strings.Contains(all, out) {
			t.Errorf("salió %q", out)
		}
	}
	comments := files[issuefile.CommentsName]
	if !strings.Contains(comments, "descripción visible") || !strings.Contains(comments, "texto-oculto") || !strings.Contains(comments, `"oculto":{"motivo":"fuera-de-tema"}`) {
		t.Errorf("comentarios: %s", comments)
	}
}

func TestExportarPideMantenerElProyectoEnCadaPaso(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	if _, err := e.svc.Request(ctx, e.proj, e.leo, false, ""); !errors.Is(err, issueexport.ErrNotAllowed) {
		t.Fatalf("un lector: %v", err)
	}
	if _, err := e.iss.Create(ctx, e.cp, conv.User(e.ana.ID, "ana"), issues.CreateInput{Title: "Uno"}); err != nil {
		t.Fatal(err)
	}

	// Pierde el permiso antes de que corra.
	row, err := e.svc.Request(ctx, e.proj, e.ana, false, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Request(ctx, e.proj, e.eva, false, ""); !errors.Is(err, issueexport.ErrBusy) {
		t.Errorf("dos a la vez: %v", err)
	}
	role := func(r string) {
		if err := e.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: e.proj.OrgID, ProjectID: e.proj.ID, UserID: &e.ana.ID, Role: r}); err != nil {
			t.Fatal(err)
		}
	}
	role("reader")
	if err := e.svc.Run(ctx, row.ID); err != nil {
		t.Fatal(err)
	}
	if got, err := e.q.GetIssueExport(ctx, row.ID); err != nil || got.State != "failed" {
		t.Fatalf("sin permiso al correr: %+v %v", got, err)
	}

	// Lo pierde antes de descargar.
	role("maintainer")
	ready := e.export(t)
	if _, _, err := e.svc.Open(ctx, e.proj, e.eva, ready.ID, ""); !errors.Is(err, issueexport.ErrNotFound) {
		t.Errorf("la de otra persona: %v", err)
	}
	role("reader")
	if _, _, err := e.svc.Open(ctx, e.proj, e.ana, ready.ID, ""); !errors.Is(err, issueexport.ErrNotAllowed) {
		t.Errorf("sin permiso al descargar: %v", err)
	}
}

func TestBorrarTextoCaducaElArchivo(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	if _, err := e.iss.Create(ctx, e.cp, conv.User(e.ana.ID, "ana"), issues.CreateInput{Title: "Uno"}); err != nil {
		t.Fatal(err)
	}
	c := e.comment(t, 1, e.eva, "una clave pegada sin querer")
	row := e.export(t)
	path := filepath.Join(e.svc.Dir, "exportaciones", row.ID.String()+".zip")
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
	if err := e.conv.DeleteComment(ctx, c, conv.User(e.eva.ID, "eva")); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.svc.Open(ctx, e.proj, e.ana, row.ID, ""); !errors.Is(err, issueexport.ErrNotReady) {
		t.Errorf("tras borrar: %v", err)
	}
	if err := e.svc.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("el archivo sigue: %v", err)
	}
}

// Un issue sin descripción cuenta como si la tuviera: al importar se le pone, y el archivo tiene que poder entrar.
func TestUnIssueSinDescripcionCuentaEnElTopeDeComentarios(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	for _, body := range []string{"con descripción", ""} {
		if _, err := e.iss.Create(ctx, e.cp, conv.User(e.ana.ID, "ana"), issues.CreateInput{Title: "Uno", Body: body}); err != nil {
			t.Fatal(err)
		}
	}
	e.comment(t, 1, e.eva, "un comentario")
	e.svc.Max = issuefile.DefaultLimits
	e.svc.Max.Comments = 2
	if row := e.export(t); row.State != "failed" || !strings.Contains(row.Error, "contando la descripción") {
		t.Fatalf("no cabe: %+v", row)
	}
	e.svc.Max.Comments = 3
	if row := e.export(t); row.State != "ready" || row.Comments != 2 {
		t.Fatalf("justo en el tope: %+v", row)
	}
}
