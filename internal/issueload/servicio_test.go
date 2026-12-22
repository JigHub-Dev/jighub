package issueload_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/db"
	"jighub/internal/dbtest"
	"jighub/internal/issuefile"
	"jighub/internal/issueload"
	"jighub/internal/store"
)

type env struct {
	pool   *pgxpool.Pool
	q      *store.Queries
	svc    *issueload.Service
	proj   store.Project
	ana    store.User // mantiene
	leo    store.User // solo lee
	eva    store.User // mantiene
	queued []string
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
	proj, err := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "nuevo", Name: "nuevo", JigdProject: "nuevo", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	e := &env{pool: pool, q: q, proj: proj}
	user := func(handle, role string) store.User {
		u, err := q.CreateUser(ctx, store.CreateUserParams{Handle: handle, DisplayName: handle})
		if err != nil {
			t.Fatal(err)
		}
		if err := q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: org.ID, ProjectID: proj.ID, UserID: &u.ID, Role: role}); err != nil {
			t.Fatal(err)
		}
		return u
	}
	e.ana, e.leo, e.eva = user("ana", "maintainer"), user("leo", "reader"), user("eva", "maintainer")
	e.svc = &issueload.Service{Pool: pool, Q: q, Authz: authz.New(q), Conv: conv.New(pool, q), Audit: audit.New(q), Dir: t.TempDir(),
		Enqueue: func(_ context.Context, _ uuid.UUID, phase string) error {
			e.queued = append(e.queued, phase)
			return nil
		}}
	return e
}

var then = time.Date(2024, 5, 1, 10, 0, 0, 0, time.UTC)

// file es un archivo de origen con dos issues; todo lo que dice de sí mismo intenta pasar por gente de aquí.
type file struct {
	issues   []issuefile.Issue
	comments []issuefile.Comment
	events   []issuefile.Event
}

func hostile() file {
	ana := issuefile.Actor{Name: "ana", Kind: "person"}
	return file{
		issues: []issuefile.Issue{
			{Number: 3, Title: "Falla al entrar", Kind: "issue", State: "open", Status: "todo", Author: ana, Assignees: []issuefile.Actor{ana},
				CreatedAt: then, UpdatedAt: then},
			{Number: 5, Title: "Otro", Kind: "idea", State: "closed", CloseReason: "resolved", Status: "todo", Author: issuefile.Actor{Name: "leo@ejemplo.com"},
				ClosedBy: "eva", CreatedAt: then, UpdatedAt: then},
		},
		comments: []issuefile.Comment{
			{ID: "a", Issue: 3, Role: "description", Author: &ana, Body: "hola @leo, ver #5 y #99, fixes otro#1", CreatedAt: then},
			{ID: "b", Issue: 3, Role: "comment", Author: &issuefile.Actor{Name: "importado:leo"}, Body: "<img src=x onerror=alert(1)>", CreatedAt: then},
		},
		events: []issuefile.Event{{Issue: 3, Kind: "assigned", Actor: ana, At: then, Data: map[string]any{"who": "leo", "kind": "person", "user_id": "x"}}},
	}
}

func pack(t *testing.T, f file) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := issuefile.NewWriter(&buf, issuefile.DefaultLimits)
	entry := func(name string, lines ...any) {
		if err := w.Entry(name); err != nil {
			t.Fatal(err)
		}
		for _, l := range lines {
			if err := w.Line(l); err != nil {
				t.Fatal(err)
			}
		}
	}
	var is, cs, es []any
	for _, x := range f.issues {
		is = append(is, x)
	}
	for _, x := range f.comments {
		cs = append(cs, x)
	}
	for _, x := range f.events {
		es = append(es, x)
	}
	entry(issuefile.LabelsName)
	entry(issuefile.MilestonesName)
	entry(issuefile.IssuesName, is...)
	entry(issuefile.CommentsName, cs...)
	entry(issuefile.EventsName, es...)
	entry(issuefile.ChangesName)
	if err := w.Close(issuefile.Manifest{Format: issuefile.Format, Version: issuefile.Version, CreatedAt: then, ExportedBy: "ana", LastNumber: 8,
		Source: issuefile.Source{URL: "https://viejo.ejemplo", Org: "equipo", Project: "jighub"}}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func (e *env) row(t *testing.T, id uuid.UUID) store.IssueFileImport {
	t.Helper()
	row, err := e.q.GetFileImport(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return row
}

func (e *env) checked(t *testing.T, f file) uuid.UUID {
	t.Helper()
	ctx := context.Background()
	row, err := e.svc.Receive(ctx, e.proj, e.ana, bytes.NewReader(pack(t, f)), "")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Run(ctx, row.ID); err != nil {
		t.Fatal(err)
	}
	return row.ID
}

func (e *env) apply(t *testing.T, id uuid.UUID) store.IssueFileImport {
	t.Helper()
	ctx := context.Background()
	if err := e.svc.Confirm(ctx, e.proj, e.ana, id, ""); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Run(ctx, id); err != nil {
		t.Fatal(err)
	}
	return e.row(t, id)
}

func (e *env) count(t *testing.T, sql string) int {
	t.Helper()
	var n int
	if err := e.pool.QueryRow(context.Background(), sql).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func (e *env) nothingEntered(t *testing.T) {
	t.Helper()
	for _, table := range []string{"issues", "conv_comments", "conv_events", "milestones", "issue_land_links"} {
		if n := e.count(t, "SELECT count(*) FROM "+table); n != 0 {
			t.Errorf("quedaron %d filas en %s", n, table)
		}
	}
	if n := e.count(t, "SELECT count(*) FROM project_numbers WHERE last_number > 0"); n != 0 {
		t.Error("quedaron números repartidos")
	}
}

func TestLoImportadoNoEsDeNadieDeAqui(t *testing.T) {
	e := setup(t)
	id := e.checked(t, hostile())
	if row := e.row(t, id); row.State != "checked" || row.Issues != 2 || row.Source != "viejo.ejemplo/equipo/jighub" || row.Neutralised == 0 {
		t.Fatalf("comprobado: %+v", row)
	}
	e.nothingEntered(t) // comprobar no escribe
	if row := e.apply(t, id); row.State != "done" {
		t.Fatalf("la fila: %+v", row)
	}
	for sql, want := range map[string]int{
		"SELECT count(*) FROM issues WHERE number IN (3, 5)":                                                                              2,
		"SELECT count(*) FROM issues WHERE author_id IS NOT NULL OR author_kind <> 'system' OR author_name NOT LIKE 'importado:%'":        0,
		"SELECT count(*) FROM conv_comments WHERE author_id IS NOT NULL OR author_kind <> 'system' OR author_name NOT LIKE 'importado:%'": 0,
		"SELECT count(*) FROM issues WHERE closed_by NOT LIKE 'importado:%'":                                                              0,
		"SELECT count(*) FROM conv_events WHERE actor_name NOT LIKE 'importado:%' OR data ->> 'who' NOT LIKE 'importado:%'":               0,
		"SELECT count(*) FROM conv_events WHERE data ? 'user_id'":                                                                         0,
		"SELECT count(*) FROM issue_assignees":                                                                                            0,
		"SELECT count(*) FROM conv_subscriptions":                                                                                         0,
		"SELECT count(*) FROM conv_notices":                                                                                               0,
		"SELECT count(*) FROM notifications":                                                                                              0,
		"SELECT count(*) FROM webhook_deliveries":                                                                                         0,
		"SELECT count(*) FROM issue_land_links":                                                                                           0,
		// Lo que apuntaba a gente o a cosas que aquí no son lo mismo queda escapado; lo que sí, se queda.
		`SELECT count(*) FROM conv_comments WHERE body LIKE '%\\@leo%' AND body LIKE '%ver #5%' AND body LIKE '%\\#99%' AND body LIKE '%otro\\#1%'`: 1,
		"SELECT count(*) FROM project_numbers WHERE last_number = 8":                                                                                1,
	} {
		if got := e.count(t, sql); got != want {
			t.Errorf("%s = %d, quería %d", sql, got, want)
		}
	}
	if _, err := os.Stat(filepath.Join(e.svc.Dir, "importaciones-issues", id.String()+".zip")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("el archivo sigue: %v", err)
	}
}

// Un `fixes #3` que entró antes de la importación no actúa sobre el #3 importado, aunque este se abriera allí antes.
func TestUnCambioAnteriorNoActuaSobreLoImportado(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	landed := time.Now().Add(-time.Hour)
	if row := e.apply(t, e.checked(t, hostile())); row.State != "done" {
		t.Fatalf("la fila: %+v", row)
	}
	for at, want := range map[time.Time]bool{landed: false, time.Now().Add(time.Hour): true} {
		got, err := e.q.IssueExistedAt(ctx, store.IssueExistedAtParams{ProjectID: e.proj.ID, Number: 3, CreatedAt: pgtype.Timestamptz{Time: at, Valid: true}})
		if err != nil || got != want {
			t.Errorf("en %v: %v %v", at, got, err)
		}
	}
}

func TestOEntraTodoONada(t *testing.T) {
	e := setup(t)
	// Lo que se ve mal al final del archivo no deja nada de lo de antes.
	bad := hostile()
	bad.comments = append(bad.comments, issuefile.Comment{ID: "z", Issue: 77, Role: "comment", CreatedAt: then})
	if row := e.row(t, e.checked(t, bad)); row.State != "failed" || !strings.Contains(row.Error, "no está") {
		t.Fatalf("la fila: %+v", row)
	}
	e.nothingEntered(t)

	// Tampoco un fallo al meterlo, con los issues ya escritos en la transacción.
	id := e.checked(t, hostile())
	e.svc.Max = issuefile.DefaultLimits
	e.svc.Max.Comments = 1
	if row := e.apply(t, id); row.State != "failed" {
		t.Fatalf("la fila: %+v", row)
	}
	e.nothingEntered(t)
}

// medidor corre antes al contar el texto, ya con todo escrito y la fila del archivo tomada.
type medidor struct {
	conv.Meter
	antes func() error
}

func (m medidor) Stored(context.Context, *store.Queries, uuid.UUID, int) error { return m.antes() }

// Un rechazo a media importación se anota aunque la transacción tenga tomada la fila: perder el permiso mientras entra.
func TestPerderElPermisoMientrasEntra(t *testing.T) {
	e := setup(t)
	id := e.checked(t, hostile())
	e.svc.Conv.Meter = medidor{antes: func() error {
		return e.q.SetProjectUserRole(context.Background(), store.SetProjectUserRoleParams{OrgID: e.proj.OrgID, ProjectID: e.proj.ID, UserID: &e.ana.ID, Role: "reader"})
	}}
	if row := e.apply(t, id); row.State != "failed" {
		t.Fatalf("la fila: %+v", row)
	}
	e.nothingEntered(t)
}

// Una descripción borrada dejaría el issue sin decir de dónde viene; y más relaciones de las que caben en el plazo no entran.
func TestSeRechazaLoQueNoSacaUnaExportacion(t *testing.T) {
	e := setup(t)
	gone := hostile()
	gone.comments[0].Deleted = true
	if row := e.row(t, e.checked(t, gone)); row.State != "failed" || !strings.Contains(row.Error, "viene borrada") {
		t.Fatalf("descripción borrada: %+v", row)
	}
	many := hostile()
	many.issues[1].BlockedBy = []int{3}
	e.svc.Max = issuefile.DefaultLimits
	e.svc.Max.Relations = 0
	if row := e.row(t, e.checked(t, many)); row.State != "failed" || !strings.Contains(row.Error, "dependencias") {
		t.Fatalf("demasiadas relaciones: %+v", row)
	}
	e.nothingEntered(t)
}

func TestSoloEntraEnUnProyectoVacioYConPermiso(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	if _, err := e.svc.Receive(ctx, e.proj, e.leo, bytes.NewReader(pack(t, hostile())), ""); !errors.Is(err, issueload.ErrNotAllowed) {
		t.Fatalf("un lector: %v", err)
	}
	if _, err := e.svc.Receive(ctx, e.proj, e.ana, strings.NewReader("no es un zip, ni se le parece"), ""); !errors.Is(err, issuefile.ErrInvalid) {
		t.Errorf("basura: %v", err)
	}
	id := e.checked(t, hostile())
	if _, err := e.svc.Receive(ctx, e.proj, e.eva, bytes.NewReader(pack(t, hostile())), ""); !errors.Is(err, issueload.ErrBusy) {
		t.Errorf("dos a la vez: %v", err)
	}
	if err := e.svc.Confirm(ctx, e.proj, e.eva, id, ""); !errors.Is(err, issueload.ErrNotFound) {
		t.Errorf("confirma otra persona: %v", err)
	}
	if err := e.svc.Confirm(ctx, e.proj, e.ana, id, ""); err != nil {
		t.Fatal(err)
	}
	// Pierde el permiso antes de que corra.
	if err := e.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: e.proj.OrgID, ProjectID: e.proj.ID, UserID: &e.ana.ID, Role: "reader"}); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Run(ctx, id); err != nil {
		t.Fatal(err)
	}
	if row := e.row(t, id); row.State != "failed" {
		t.Fatalf("sin permiso: %+v", row)
	}
	e.nothingEntered(t)

	// Alguien repartió un número entre la comprobación y la confirmación.
	row, err := e.svc.Receive(ctx, e.proj, e.eva, bytes.NewReader(pack(t, hostile())), "")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Run(ctx, row.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Confirm(ctx, e.proj, e.eva, row.ID, ""); err != nil {
		t.Fatal(err)
	}
	// Confirmado, aquí no se reparten números; y si aun así apareciera uno, no entra nada.
	if _, err := e.q.NextProjectNumber(ctx, e.proj.ID); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("repartir con un archivo por entrar: %v", err)
	}
	if _, err := e.pool.Exec(ctx, "INSERT INTO project_numbers (project_id, last_number) VALUES ($1, 1)", e.proj.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Run(ctx, row.ID); err != nil {
		t.Fatal(err)
	}
	if got := e.row(t, row.ID); got.State != "failed" || e.count(t, "SELECT count(*) FROM issues") != 0 {
		t.Fatalf("con un número repartido: %+v", got)
	}
}

func TestUnNombreSoloSeEnlazaSiLoConfirmaEsaCuenta(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	e.apply(t, e.checked(t, hostile()))
	if err := e.svc.Propose(ctx, e.proj, e.leo, "importado:ana", "leo"); !errors.Is(err, issueload.ErrNotAllowed) {
		t.Errorf("un lector propone: %v", err)
	}
	if err := e.svc.Propose(ctx, e.proj, e.ana, "importado:ana", "leo"); err != nil {
		t.Fatal(err)
	}
	links, err := e.svc.Links(ctx, e.proj)
	if err != nil || len(links) != 1 || links[0].Confirmed {
		t.Fatalf("proponer no enlaza: %+v %v", links, err)
	}
	if err := e.svc.Accept(ctx, e.proj, e.eva, "importado:ana", ""); !errors.Is(err, issueload.ErrNotFound) {
		t.Errorf("confirma otra cuenta: %v", err)
	}
	if err := e.svc.Accept(ctx, e.proj, e.leo, "importado:ana", ""); err != nil {
		t.Fatal(err)
	}
	if n := e.count(t, "SELECT count(*) FROM issues WHERE author_id IS NOT NULL"); n != 0 {
		t.Error("enlazar cambió la autoría")
	}
}

// El archivo trae 2 comentarios y a un issue le falta la descripción: entran 3, y el tope cuenta los 3.
func TestLaDescripcionQueSePoneCuentaEnElTope(t *testing.T) {
	e := setup(t)
	e.svc.Max = issuefile.DefaultLimits
	e.svc.Max.Comments = 2
	if row := e.row(t, e.checked(t, hostile())); row.State != "failed" || !strings.Contains(row.Error, "contando la descripción") {
		t.Fatalf("no cabe: %+v", row)
	}
	e.nothingEntered(t)
	e.svc.Max.Comments = 3
	if row := e.apply(t, e.checked(t, hostile())); row.State != "done" {
		t.Fatalf("justo en el tope: %+v", row)
	}
}

// Los datos de los eventos ocupan espacio: un archivo de eventos gordos no entra gratis.
func TestLosDatosDeLosEventosCuentanEnElEspacio(t *testing.T) {
	e := setup(t)
	e.svc.Conv.Meter = &accounts.TextLimit{}
	f := hostile()
	lost := make([]any, 50)
	for i := range lost {
		lost[i] = strings.Repeat("x", 50)
	}
	f.events = []issuefile.Event{{Issue: 3, Kind: "transferred_in", Actor: issuefile.Actor{Name: "ana"}, At: then, Data: map[string]any{"labels_lost": lost}}}
	if row := e.apply(t, e.checked(t, f)); row.State != "done" {
		t.Fatalf("la fila: %+v", row)
	}
	events := e.count(t, "SELECT sum(octet_length(data::text)) FROM conv_events")
	texts := e.count(t, "SELECT (SELECT sum(octet_length(body)) FROM conv_comments) + (SELECT sum(octet_length(title)) FROM issues)")
	if got := e.count(t, "SELECT bytes FROM project_text"); events < 2500 || got < texts+2500 {
		t.Fatalf("contado %d, textos %d, datos de eventos %d", got, texts, events)
	}
}
