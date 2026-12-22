package migrate_test

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/dbtest"
	"jighub/internal/issueimport"
	"jighub/internal/issues"
	"jighub/internal/jigd"
	"jighub/internal/labels"
	"jighub/internal/migrate"
	"jighub/internal/onboarding"
	"jighub/internal/releases"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/tope"
	"jighub/internal/trunks"
)

// Estas pruebas necesitan PostgreSQL (JIGHUB_TEST_DATABASE_URL, scripts/jig/env.sh). No necesitan jigd ni git: GitHub es un servidor
// falso (fake_test.go), el espejo de jigd es fakeMirror y la importación del código es fakeCode.

const source = "github.com/acme/app"

// fakeCode es la importación del código (internal/onboarding): crea la fila de la importación y deja que la prueba la termine a mano.
type fakeCode struct {
	e        *env
	started  []onboarding.ImportRequest
	resumed  []uuid.UUID
	canceled []uuid.UUID
}

func (c *fakeCode) StartImport(ctx context.Context, caller accounts.Caller, in onboarding.ImportRequest) (store.ProjectImport, error) {
	c.started = append(c.started, in)
	by := caller.Actor.ID
	return c.e.q.CreateImport(ctx, store.CreateImportParams{ID: uuid.New(), OrgID: in.Org.ID, RequestedBy: &by, SourceUrl: in.URL, Branch: in.Branch, History: true,
		Slug: in.Name, Name: in.Name, Description: in.Description, Visibility: in.Visibility, JigdProject: in.Org.Slug + "-" + in.Name})
}

func (c *fakeCode) Resume(_ context.Context, _ accounts.Caller, id uuid.UUID, _ string) (store.ProjectImport, error) {
	c.resumed = append(c.resumed, id)
	return store.ProjectImport{ID: id}, nil
}

func (c *fakeCode) Cancel(_ context.Context, _ accounts.Caller, id uuid.UUID) error {
	c.canceled = append(c.canceled, id)
	return nil
}

type env struct {
	t       *testing.T
	ctx     context.Context
	pool    *pgxpool.Pool
	q       *store.Queries
	svc     *migrate.Service
	gh      *fakeGitHub
	mirror  *fakeMirror
	code    *fakeCode
	org     store.Organization
	admin   store.User
	lector  store.User
	proj    store.Project
	cp      conv.Project
	lab     *labels.Service
	enqueue []uuid.UUID
}

func newEnv(t *testing.T) *env {
	t.Helper()
	admin0 := dbtest.Pool(t)
	pool := dbtest.CloudPool(t, admin0)
	ctx := rls.Maintenance(context.Background(), "prueba")
	q := store.New(pool)
	org, err := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	if err != nil {
		t.Fatal(err)
	}
	mk := func(h string) store.User {
		u, err := q.CreateUser(ctx, store.CreateUserParams{Handle: h, DisplayName: h})
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	admin, lector := mk("admin"), mk("lector")
	if err := q.SetInstanceAdmin(ctx, store.SetInstanceAdminParams{ID: admin.ID, IsInstanceAdmin: true}); err != nil {
		t.Fatal(err)
	}
	if admin, err = q.GetUser(ctx, admin.ID); err != nil {
		t.Fatal(err)
	}
	proj, err := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "app", Name: "app", JigdProject: "equipo-app", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	cv := conv.New(pool, q)
	lab := labels.New(q, cv)
	iss := issues.New(pool, q, cv, lab)
	e := &env{t: t, ctx: ctx, pool: pool, q: q, org: org, admin: admin, lector: lector, proj: proj, lab: lab,
		cp: conv.Project{ID: proj.ID, OrgID: org.ID, OrgSlug: "equipo", Slug: "app"}}
	e.gh = newFakeGitHub(t)
	e.gh.seed()
	// El tronco de jig tiene 6 cambios; solo el @5 tiene el SHA del pull request #1.
	e.mirror = &fakeMirror{tip: 6, shas: map[uint64]string{5: shaPull1}}
	e.code = &fakeCode{e: e}
	e.svc = &migrate.Service{Pool: pool, Q: q, Authz: authz.New(q), Code: e.code, Labels: lab, Issues: iss, Releases: releases.New(q, nil, trunks.New(q, &fakeMarks{}), lab, t.TempDir()),
		IssueMgr: issueimport.NewManager(iss), Mirror: e.mirror, MasterKey: bytes.Repeat([]byte{7}, 32), Bases: map[string]string{"github": e.gh.url()},
		Enqueue: func(_ context.Context, _ pgx.Tx, id uuid.UUID) error {
			e.enqueue = append(e.enqueue, id)
			return nil
		}}
	return e
}

// fakeMarks es lo justo de jigd para poner el marcador de una versión.
type fakeMarks struct{ markers []jigd.MarkerInfo }

func (*fakeMarks) Trunks(context.Context, string) (jigd.TrunksResult, error) {
	return jigd.TrunksResult{}, nil
}
func (*fakeMarks) TrunkCreate(context.Context, string, jigd.TrunkCreateInput) error { return nil }
func (*fakeMarks) TrunkClose(context.Context, string, jigd.TrunkCloseInput) error   { return nil }
func (m *fakeMarks) Markers(context.Context, string) (jigd.MarkersResult, error) {
	return jigd.MarkersResult{Markers: m.markers}, nil
}
func (m *fakeMarks) MarkCreate(_ context.Context, _, name, kind string, tx uint64, _, by string) error {
	m.markers = append(m.markers, jigd.MarkerInfo{Name: name, Kind: kind, Tx: tx, CreatedBy: by})
	return nil
}
func (*fakeMarks) MarkDelete(context.Context, string, string, string, string) error       { return nil }
func (*fakeMarks) MarkMove(context.Context, string, string, uint64, string, string) error { return nil }

func (e *env) caller(u store.User) accounts.Caller {
	return accounts.Caller{Actor: authz.ActorOf(u), IP: "203.0.113.7"}
}

// existing pide migrar a un proyecto que ya existe, con todas las piezas menos el código.
func (e *env) existing(pieces ...string) migrate.StartRequest {
	if len(pieces) == 0 {
		pieces = []string{migrate.PieceLabels, migrate.PieceMilestones, migrate.PieceIssues, migrate.PieceReleases, migrate.PiecePulls}
	}
	p := e.proj
	return migrate.StartRequest{Provider: "github", Repo: "acme/app", Org: e.org, Target: migrate.TargetExisting, Project: &p, Pieces: pieces, IncludeClosed: true}
}

// fresh pide migrar a un proyecto nuevo.
func (e *env) fresh(name string, pieces ...string) migrate.StartRequest {
	return migrate.StartRequest{Provider: "github", Repo: "acme/app", Org: e.org, Target: migrate.TargetNew, Name: name, Visibility: "private", Pieces: pieces, IncludeClosed: true}
}

func (e *env) start(req migrate.StartRequest) store.Migration {
	e.t.Helper()
	m, err := e.svc.Start(e.ctx, e.caller(e.admin), req)
	if err != nil {
		e.t.Fatalf("Start: %v", err)
	}
	return m
}

func (e *env) run(id uuid.UUID) time.Duration {
	e.t.Helper()
	wait, err := e.svc.Run(rls.WithOrg(e.ctx, e.org.ID), id, false)
	if err != nil {
		e.t.Fatalf("Run: %v", err)
	}
	return wait
}

func (e *env) get(id uuid.UUID) store.Migration {
	e.t.Helper()
	m, err := e.q.GetMigration(e.ctx, id)
	if err != nil {
		e.t.Fatal(err)
	}
	return m
}

func (e *env) step(id uuid.UUID, piece string) store.MigrationStep {
	e.t.Helper()
	s, err := e.q.GetMigrationStep(e.ctx, store.GetMigrationStepParams{MigrationID: id, Piece: piece})
	if err != nil {
		e.t.Fatalf("pieza %s: %v", piece, err)
	}
	return s
}

func (e *env) notes(id uuid.UUID) map[string]store.MigrationNote {
	e.t.Helper()
	rows, err := e.q.ListMigrationNotes(e.ctx, store.ListMigrationNotesParams{MigrationID: id, Limit: 100})
	if err != nil {
		e.t.Fatal(err)
	}
	out := map[string]store.MigrationNote{}
	for _, n := range rows {
		out[n.Piece+"/"+n.Ref] = n
	}
	return out
}

func wantKind(t *testing.T, err error, kind accounts.Kind) {
	t.Helper()
	var ae *accounts.Error
	if !errors.As(err, &ae) || ae.Kind != kind {
		t.Fatalf("se esperaba un error de tipo %v, llegó: %v", kind, err)
	}
}

func wantStep(t *testing.T, s store.MigrationStep, total, created, existing, unlinked, failed int32) {
	t.Helper()
	if s.State != migrate.StepDone || s.Total != total || s.Created != created || s.Existing != existing || s.Unlinked != unlinked || s.Failed != failed {
		t.Errorf("pieza %s = estado %s, total %d, nuevos %d, ya estaban %d, sin enlazar %d, fallaron %d; quería done, %d, %d, %d, %d, %d",
			s.Piece, s.State, s.Total, s.Created, s.Existing, s.Unlinked, s.Failed, total, created, existing, unlinked, failed)
	}
}

func (e *env) count(sql string, args ...any) int {
	e.t.Helper()
	var n int
	if err := e.pool.QueryRow(e.ctx, sql, args...).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

// ---- pedir una migración ----

func TestStartValidaYEncola(t *testing.T) {
	e := newEnv(t)
	e.gh.token = "tok-secreto"
	req := e.existing(migrate.PieceLabels, migrate.PieceMilestones)
	req.Token = "tok-secreto"
	m := e.start(req)
	if m.State != migrate.StQueued || m.Source != source || m.Provider != "github" || m.Target != migrate.TargetExisting || m.ProjectID == nil || *m.ProjectID != e.proj.ID ||
		m.Slug != "app" || !m.IncludeClosed || strings.Join(m.Pieces, ",") != "labels,milestones" {
		t.Errorf("ficha = %+v", m)
	}
	if len(e.enqueue) != 1 || e.enqueue[0] != m.ID {
		t.Errorf("debe ponerse en la cola una vez: %v", e.enqueue)
	}
	// El token se guarda cifrado, con vencimiento, y no aparece en ninguna parte de la ficha.
	if len(m.TokenSealed) == 0 || bytes.Contains(m.TokenSealed, []byte("tok-secreto")) || !m.TokenExpiresAt.Valid {
		t.Errorf("token cifrado = %d bytes, vence %v", len(m.TokenSealed), m.TokenExpiresAt)
	}
	if left := time.Until(m.TokenExpiresAt.Time); left < 23*time.Hour || left > 25*time.Hour {
		t.Errorf("el token debe vivir 24 horas, vive %v", left)
	}
	steps, err := e.q.ListMigrationSteps(e.ctx, m.ID)
	if err != nil || len(steps) != 2 || steps[0].Piece != "labels" || steps[1].Piece != "milestones" || steps[0].State != migrate.StepPending {
		t.Errorf("piezas = %+v, %v", steps, err)
	}
	// Repetir el formulario mientras la primera vive no lanza una segunda.
	_, err = e.svc.Start(e.ctx, e.caller(e.admin), req)
	wantKind(t, err, accounts.KindConflict)
	if len(e.enqueue) != 1 {
		t.Errorf("la repetida no debe encolarse: %v", e.enqueue)
	}
}

func TestStartRechazaLoQueNoSePuedeHacer(t *testing.T) {
	e := newEnv(t)
	ctx := e.ctx
	admin, lector := e.caller(e.admin), e.caller(e.lector)

	for name, tc := range map[string]struct {
		mod  func(*migrate.StartRequest)
		who  accounts.Caller
		kind accounts.Kind
	}{
		"sin piezas":                 {func(r *migrate.StartRequest) { r.Pieces = nil }, admin, accounts.KindInvalid},
		"pieza que no existe":        {func(r *migrate.StartRequest) { r.Pieces = []string{"paquetes"} }, admin, accounts.KindInvalid},
		"solo el código en uno vivo": {func(r *migrate.StartRequest) { r.Pieces = []string{migrate.PieceCode} }, admin, accounts.KindInvalid},
		"token con espacios":         {func(r *migrate.StartRequest) { r.Token = "dos palabras" }, admin, accounts.KindInvalid},
		"repositorio mal escrito":    {func(r *migrate.StartRequest) { r.Repo = "no es un repo" }, admin, accounts.KindInvalid},
		"destino sin elegir":         {func(r *migrate.StartRequest) { r.Target = "" }, admin, accounts.KindInvalid},
		"sin proyecto de destino":    {func(r *migrate.StartRequest) { r.Project = nil }, admin, accounts.KindInvalid},
		"proyecto de otra org":       {func(r *migrate.StartRequest) { p := *r.Project; p.OrgID = uuid.New(); r.Project = &p }, admin, accounts.KindInvalid},
		"repositorio que no existe":  {func(r *migrate.StartRequest) { r.Repo = "acme/privado" }, admin, accounts.KindInvalid},
		"sin permiso en el proyecto": {func(*migrate.StartRequest) {}, lector, accounts.KindForbidden},
		"un agente no migra":         {func(*migrate.StartRequest) {}, accounts.Caller{Actor: authz.Actor{ID: uuid.New(), Kind: "agent", Handle: "bot"}}, accounts.KindForbidden},
		"sin sesión":                 {func(*migrate.StartRequest) {}, accounts.Caller{}, accounts.KindForbidden},
	} {
		req := e.existing(migrate.PieceLabels)
		tc.mod(&req)
		if _, err := e.svc.Start(ctx, tc.who, req); err == nil {
			t.Errorf("%s: debía fallar", name)
		} else if ae := new(*accounts.Error); !errors.As(err, ae) || (*ae).Kind != tc.kind {
			t.Errorf("%s: error = %v, quería tipo %v", name, err, tc.kind)
		}
	}
	// Un proyecto nuevo pide poder crear proyectos en la organización.
	_, err := e.svc.Start(ctx, lector, e.fresh("nuevo", migrate.PieceLabels))
	wantKind(t, err, accounts.KindForbidden)
	// Un nombre que jig no admite se dice antes de encolar nada.
	_, err = e.svc.Start(ctx, admin, e.fresh("Con Espacios", migrate.PieceLabels))
	if err == nil {
		t.Error("un nombre de proyecto con espacios debe fallar")
	}
	if n := e.count("SELECT count(*) FROM migrations"); n != 0 || len(e.enqueue) != 0 || len(e.code.started) != 0 {
		t.Errorf("nada de lo rechazado debe quedar: %d migraciones, %d en cola, %d importaciones", n, len(e.enqueue), len(e.code.started))
	}
	// El repositorio que no existe se dice con las palabras de GitHub, sin dejar rastro.
	req := e.existing(migrate.PieceLabels)
	req.Repo = "acme/privado"
	if _, err := e.svc.Start(ctx, admin, req); err == nil || !strings.Contains(err.Error(), "no encontró") {
		t.Errorf("repositorio inexistente: %v", err)
	}
	// Sin cola conectada no se acepta nada.
	e.svc.Enqueue = nil
	if _, err := e.svc.Start(ctx, admin, e.existing(migrate.PieceLabels)); err == nil {
		t.Error("sin cola debe fallar")
	}
}

// ---- hacer una migración ----

func TestMigraTodoEnUnProyectoQueYaExiste(t *testing.T) {
	e := newEnv(t)
	e.gh.token = "tok-secreto"
	req := e.existing()
	req.Token = "tok-secreto"
	m := e.start(req)
	if wait := e.run(m.ID); wait != 0 {
		t.Fatalf("la migración debía terminar de una vez, pidió esperar %v", wait)
	}
	done := e.get(m.ID)
	if done.State != migrate.StDone || done.FinishedAt.Valid == false || done.TokenSealed != nil || done.Error != "" || done.Attempts != 1 {
		t.Fatalf("migración = estado %s, error %q, token %d bytes, intentos %d", done.State, done.Error, len(done.TokenSealed), done.Attempts)
	}
	if done.Requests == 0 {
		t.Error("debe contar las peticiones que hizo")
	}
	// Todas las peticiones de la migración llevaron el token (y solo ese): se abrió desde la base, donde estaba cifrado.
	for i, a := range e.gh.authHeaders() {
		if a != "Bearer tok-secreto" {
			t.Errorf("petición %d con Authorization %q", i, a)
		}
	}

	// Etiquetas: bug y documentación ya vienen de serie en la organización; «Área: web» se crea con su color.
	s := e.step(m.ID, "labels")
	if s.State != migrate.StepDone || s.Total != 3 || s.Failed != 0 || s.Created+s.Existing != 3 || s.Created < 1 {
		t.Errorf("etiquetas = %+v", s)
	}
	have, err := e.lab.Effective(e.ctx, e.cp)
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]labels.Label{}
	for _, l := range have {
		byName[strings.ToLower(l.Name)] = l
	}
	if l, ok := byName["área: web"]; !ok || l.Color != "0e8a16" || l.Description != "Todo lo de la web" {
		t.Errorf("«Área: web» = %+v (%v)", l, ok)
	}
	if _, ok := byName["pull request"]; !ok {
		t.Error("los pull requests que entran como issue llevan la etiqueta «pull request»")
	}

	// Hitos.
	wantStep(t, e.step(m.ID, "milestones"), 2, 2, 0, 0, 0)
	for _, title := range []string{"v0.9", "v1.0"} {
		if _, err := e.q.GetMilestoneByTitle(e.ctx, store.GetMilestoneByTitleParams{ProjectID: e.proj.ID, Lower: title}); err != nil {
			t.Errorf("falta el hito %s: %v", title, err)
		}
	}

	// Issues: los dos issues entran; los tres pull requests que GitHub mezcla en la lista van en su pieza.
	is := e.step(m.ID, "issues")
	if is.State != migrate.StepDone || is.Created != 2 || is.Failed != 0 || !strings.Contains(is.Detail, "3 de la lista eran pull requests") {
		t.Errorf("issues = %+v", is)
	}
	for n, want := range map[int]bool{4: true, 5: true, 1: false} {
		st, err := e.svc.Issues.ImportStateOf(e.ctx, e.cp, source, n)
		if err != nil || st.Known != want {
			t.Errorf("issue de origen #%d: conocido=%v (%v), quería %v", n, st.Known, err, want)
		}
	}

	// Versiones: ninguna cae en un @N conocido, así que ninguna tiene marcador; todas dejan su nota con el texto de origen.
	wantStep(t, e.step(m.ID, "releases"), 4, 0, 0, 4, 0)
	notes := e.notes(m.ID)
	for ref, want := range map[string]string{
		"releases/V1.0.0":     "no aparece en el tronco",
		"releases/v0.9":       "no aparece en el tronco",
		"releases/v1.1.0-rc1": "borrador",
		"releases/sin-tag":    "no dijo a qué commit",
		"pulls/#3":            "no aparece en el tronco",
	} {
		if n, ok := notes[ref]; !ok || !strings.Contains(n.Message, want) {
			t.Errorf("nota %s = %+v (%v), debía decir %q", ref, n, ok, want)
		}
	}
	if n := notes["releases/V1.0.0"]; !strings.Contains(n.Message, "no había exportado 5 cambios") || !strings.Contains(n.Body, `\#7`) || !strings.Contains(n.Body, "quedó `v1.0.0`") ||
		n.Url != "https://github.com/acme/app/releases/tag/V1.0.0" {
		t.Errorf("la nota de V1.0.0 guarda el texto de origen y explica el cambio de nombre: %+v", n)
	}
	if len(notes) != 5 {
		t.Errorf("notas = %d, quería 5 (cuatro versiones y el pull request #3)", len(notes))
	}

	// Pull requests: el #1 cuelga del @5, el #2 y el #3 quedan como issues cerrados, y el #3 dice por qué no tiene @N.
	wantStep(t, e.step(m.ID, "pulls"), 3, 2, 0, 1, 0)
	pi, err := e.q.GetPullImport(e.ctx, store.GetPullImportParams{ProjectID: e.proj.ID, Source: source, SourceNumber: 1})
	if err != nil || pi.Tx != 5 || pi.Title != "Agrega el login" {
		t.Fatalf("el PR #1 debe colgar del @5: %+v, %v", pi, err)
	}
	if of, err := e.q.PullImportsOfLand(e.ctx, store.PullImportsOfLandParams{ProjectID: e.proj.ID, Tx: 5}); err != nil || len(of) != 1 || of[0].SourceNumber != 1 {
		t.Errorf("pull requests del @5 = %+v, %v", of, err)
	}
	desc, err := e.q.EnsureDescription(e.ctx, store.EnsureDescriptionParams{ProjectID: e.proj.ID, SubjectKind: "land", SubjectKey: "5"})
	if err != nil || !strings.Contains(desc.Body, "**Agrega el login**") || !strings.Contains(desc.Body, `\#4`) || desc.AuthorName != "github:octo-cat" {
		t.Errorf("descripción del @5 = %q de %q (%v)", desc.Body, desc.AuthorName, err)
	}
	got, err := e.q.ListPullImportedComments(e.ctx, store.ListPullImportedCommentsParams{ProjectID: e.proj.ID, Source: source, SourceNumber: 1})
	if err != nil || len(got) != 3 {
		t.Errorf("conversación del PR #1 = %+v, %v (un comentario, una reseña con texto y uno de línea)", got, err)
	}
	// Descripción más sus tres comentarios.
	if n := e.count("SELECT count(*) FROM conv_comments WHERE project_id = $1 AND subject_kind = 'land' AND subject_key = '5'", e.proj.ID); n != 4 {
		t.Errorf("hilo del @5 = %d, quería 4", n)
	}
	for _, n := range []int{2, 3} {
		st, err := e.svc.Issues.ImportStateOf(e.ctx, e.cp, source+"/pulls", n)
		if err != nil || !st.Known {
			t.Errorf("el PR #%d debía entrar como issue cerrado: %+v, %v", n, st, err)
		}
	}
	if st, _ := e.svc.Issues.ImportStateOf(e.ctx, e.cp, source+"/pulls", 1); st.Known {
		t.Error("el PR #1 tiene @N: no debe duplicarse como issue")
	}

	// El espejo se lee una sola vez para toda la migración, y antes se le pide ponerse al día.
	if len(e.mirror.ops) != 1 || e.mirror.ops[0] != "git_mirror" || e.mirror.args[0]["project"] != "equipo-app" {
		t.Errorf("llamadas al espejo = %v %v", e.mirror.ops, e.mirror.args)
	}

	// Lo que ve la pantalla.
	v, err := e.svc.View(e.ctx, done)
	if err != nil || len(v.Steps) != 5 || v.Steps[0].Title == "" || v.NoteCount["releases"] != 4 || v.NoteCount["pulls"] != 1 || len(v.Notes) != 5 {
		t.Fatalf("vista = %d piezas, notas %v, %d notas, %v", len(v.Steps), v.NoteCount, len(v.Notes), err)
	}
	if len(v.Log) == 0 || v.Log[0].Text != "Migración lista" {
		t.Errorf("la bitácora va de la línea más nueva a la más vieja: %+v", v.Log)
	}
	// Una migración terminada no hace nada si la cola la vuelve a despertar.
	if wait, err := e.svc.Run(rls.WithOrg(e.ctx, e.org.ID), m.ID, false); wait != 0 || err != nil {
		t.Errorf("Run sobre una migración terminada: %v, %v", wait, err)
	}
}

func TestMigrarDosVecesNoDuplicaNada(t *testing.T) {
	e := newEnv(t)
	first := e.start(e.existing())
	e.run(first.ID)
	if st := e.get(first.ID).State; st != migrate.StDone {
		t.Fatalf("la primera quedó %s", st)
	}
	issuesBefore := e.count("SELECT count(*) FROM issues WHERE project_id = $1", e.proj.ID)
	commentsBefore := e.count("SELECT count(*) FROM conv_comments WHERE project_id = $1", e.proj.ID)

	second := e.start(e.existing())
	e.run(second.ID)
	if st := e.get(second.ID); st.State != migrate.StDone {
		t.Fatalf("la segunda quedó %s: %s", st.State, st.Error)
	}
	wantStep(t, e.step(second.ID, "labels"), 3, 0, 3, 0, 0)
	wantStep(t, e.step(second.ID, "milestones"), 2, 0, 2, 0, 0)
	if s := e.step(second.ID, "issues"); s.Created != 0 || s.Existing != 2 || s.Failed != 0 {
		t.Errorf("issues de la segunda = %+v", s)
	}
	// Lo que no cambió en el origen se salta: ni siquiera se vuelve a pedir su conversación.
	wantStep(t, e.step(second.ID, "pulls"), 3, 0, 3, 0, 0)
	if n := e.count("SELECT count(*) FROM issues WHERE project_id = $1", e.proj.ID); n != issuesBefore {
		t.Errorf("issues: %d antes, %d después", issuesBefore, n)
	}
	if n := e.count("SELECT count(*) FROM conv_comments WHERE project_id = $1", e.proj.ID); n != commentsBefore {
		t.Errorf("comentarios: %d antes, %d después", commentsBefore, n)
	}
	if n := e.count("SELECT count(*) FROM pull_import_comments WHERE project_id = $1", e.proj.ID); n != 3 {
		t.Errorf("comentarios importados del PR #1 = %d, quería 3", n)
	}
	if n := e.count("SELECT count(*) FROM pull_imports WHERE project_id = $1", e.proj.ID); n != 1 {
		t.Errorf("pull_imports = %d, quería 1", n)
	}
}

func TestPullRequestUnidoConDescripcionPreviaLaDejaComoComentario(t *testing.T) {
	e := newEnv(t)
	d, err := e.q.EnsureDescription(e.ctx, store.EnsureDescriptionParams{ProjectID: e.proj.ID, SubjectKind: "land", SubjectKey: "5"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.SetImportedDescription(e.ctx, store.SetImportedDescriptionParams{ID: d.ID, Body: "La descripción que ya tenía el cambio", AuthorName: "ana",
		CreatedAt: pgtype.Timestamptz{Time: time.Now(), Valid: true}}); err != nil {
		t.Fatal(err)
	}
	m := e.start(e.existing(migrate.PiecePulls))
	e.run(m.ID)
	if st := e.get(m.ID); st.State != migrate.StDone {
		t.Fatalf("migración %s: %s", st.State, st.Error)
	}
	after, err := e.q.EnsureDescription(e.ctx, store.EnsureDescriptionParams{ProjectID: e.proj.ID, SubjectKind: "land", SubjectKey: "5"})
	if err != nil || after.Body != "La descripción que ya tenía el cambio" {
		t.Errorf("la descripción propia no se pisa: %q (%v)", after.Body, err)
	}
	// Descripción previa, el texto del PR como comentario y los tres comentarios de su conversación.
	if n := e.count("SELECT count(*) FROM conv_comments WHERE project_id = $1 AND subject_kind = 'land' AND subject_key = '5'", e.proj.ID); n != 5 {
		t.Errorf("hilo del @5 = %d, quería 5", n)
	}
}

func TestLimiteDePeticionesEsperaYSigueDondeSeQuedo(t *testing.T) {
	e := newEnv(t)
	m := e.start(e.existing(migrate.PieceLabels, migrate.PieceMilestones, migrate.PieceIssues))
	// Tres peticiones alcanzan para las etiquetas (dos páginas) y los hitos (una); los issues se topan con el límite.
	e.gh.setBudget(3)
	wait := e.run(m.ID)
	if wait < 30*time.Minute || wait > 38*time.Minute {
		t.Fatalf("debe esperar a que GitHub libere el límite (en unos 37 minutos), pidió %v", wait)
	}
	w := e.get(m.ID)
	if w.State != migrate.StWaiting || !w.WaitUntil.Valid || !strings.Contains(w.Detail, "límite") || w.Error != "" {
		t.Errorf("migración en espera = estado %s, espera hasta %v, detalle %q, error %q", w.State, w.WaitUntil, w.Detail, w.Error)
	}
	if s := e.step(m.ID, "labels"); s.State != migrate.StepDone {
		t.Errorf("etiquetas = %s", s.State)
	}
	if s := e.step(m.ID, "milestones"); s.State != migrate.StepDone {
		t.Errorf("hitos = %s", s.State)
	}
	if s := e.step(m.ID, "issues"); s.State != migrate.StepWaiting {
		t.Errorf("issues = %s, quería waiting", s.State)
	}
	labelCalls := e.gh.countPaths("/repos/acme/app/labels")

	// Pasado el límite la cola vuelve a llamar: las piezas hechas no se repiten.
	e.gh.setBudget(0)
	if wait := e.run(m.ID); wait != 0 {
		t.Fatalf("segunda vuelta: pidió esperar %v", wait)
	}
	d := e.get(m.ID)
	if d.State != migrate.StDone || d.Error != "" {
		t.Fatalf("migración = %s: %s", d.State, d.Error)
	}
	if s := e.step(m.ID, "issues"); s.State != migrate.StepDone || s.Created != 2 {
		t.Errorf("issues = %+v", s)
	}
	if n := e.gh.countPaths("/repos/acme/app/labels"); n != labelCalls {
		t.Errorf("las etiquetas se pidieron otra vez: %d peticiones antes, %d después", labelCalls, n)
	}
}

func TestFalloPermanenteSeReanudaConTokenNuevo(t *testing.T) {
	e := newEnv(t)
	e.gh.token = "tok-viejo"
	req := e.existing(migrate.PieceLabels, migrate.PieceMilestones)
	req.Token = "tok-viejo"
	m := e.start(req)
	e.gh.token = "tok-nuevo" // el token se revocó entre el formulario y el trabajo
	if wait := e.run(m.ID); wait != 0 {
		t.Fatalf("un fallo permanente no espera: %v", wait)
	}
	f := e.get(m.ID)
	if f.State != migrate.StFailed || f.ErrorCode != migrate.CodeAuth || f.Error == "" || f.TokenSealed != nil || !f.FinishedAt.Valid {
		t.Fatalf("migración = estado %s, código %q, error %q, token %d bytes", f.State, f.ErrorCode, f.Error, len(f.TokenSealed))
	}
	for _, text := range []string{f.Error, f.Detail, string(f.Log)} {
		if strings.Contains(text, "tok-viejo") || strings.Contains(text, "tok-nuevo") {
			t.Errorf("un token se coló en un texto de la migración: %q", text)
		}
	}
	if s := e.step(m.ID, "labels"); s.State != migrate.StepFailed || s.Error == "" {
		t.Errorf("etiquetas = %+v", s)
	}
	// Una migración que falló no se puede cancelar; una que no falló no se puede reanudar.
	wantKind(t, e.svc.Cancel(e.ctx, e.caller(e.admin), m.ID), accounts.KindConflict)
	if _, err := e.svc.Resume(e.ctx, e.caller(e.lector), m.ID, "tok-nuevo"); err == nil {
		t.Error("quien no ve la migración no puede reanudarla")
	} else {
		wantKind(t, err, accounts.KindNotFound)
	}
	if _, err := e.svc.Resume(e.ctx, e.caller(e.admin), m.ID, "con espacio"); err == nil {
		t.Error("un token con espacios debe rechazarse al reanudar")
	}

	r, err := e.svc.Resume(e.ctx, e.caller(e.admin), m.ID, "tok-nuevo")
	if err != nil || r.State != migrate.StQueued || r.TokenSealed == nil || r.Error != "" || r.FinishedAt.Valid {
		t.Fatalf("Resume: %+v, %v", r, err)
	}
	if len(e.enqueue) != 2 || e.enqueue[1] != m.ID {
		t.Errorf("reanudar vuelve a encolar: %v", e.enqueue)
	}
	e.run(m.ID)
	if d := e.get(m.ID); d.State != migrate.StDone || d.TokenSealed != nil {
		t.Fatalf("migración reanudada = %s: %s", d.State, d.Error)
	}
	_, err = e.svc.Resume(e.ctx, e.caller(e.admin), m.ID, "")
	wantKind(t, err, accounts.KindConflict)
}

func TestCancelarDejaLoTraidoYSoltaElToken(t *testing.T) {
	e := newEnv(t)
	req := e.existing(migrate.PieceLabels)
	req.Token = "tok-x"
	e.gh.token = "tok-x"
	m := e.start(req)
	if err := e.svc.Cancel(e.ctx, e.caller(e.lector), m.ID); err == nil {
		t.Fatal("quien no la ve no puede cancelarla")
	} else {
		wantKind(t, err, accounts.KindNotFound)
	}
	if err := e.svc.Cancel(e.ctx, e.caller(e.admin), m.ID); err != nil {
		t.Fatal(err)
	}
	c := e.get(m.ID)
	if c.State != migrate.StCanceled || c.TokenSealed != nil || !c.FinishedAt.Valid {
		t.Errorf("migración = %s, token %d bytes", c.State, len(c.TokenSealed))
	}
	wantKind(t, e.svc.Cancel(e.ctx, e.caller(e.admin), m.ID), accounts.KindConflict)
	// Si la cola despierta una migración cancelada no hace nada.
	if wait, err := e.svc.Run(rls.WithOrg(e.ctx, e.org.ID), m.ID, false); wait != 0 || err != nil || e.get(m.ID).State != migrate.StCanceled {
		t.Errorf("Run sobre una cancelada: %v, %v", wait, err)
	}
	// Cancelada, se puede volver a pedir.
	e.gh.token = ""
	e.start(e.existing(migrate.PieceLabels))
}

func TestGetSoloLoVeQuienLaPidioOQuienPuedeCrearProyectos(t *testing.T) {
	e := newEnv(t)
	m := e.start(e.existing(migrate.PieceLabels))
	if got, err := e.svc.Get(e.ctx, e.caller(e.admin), m.ID); err != nil || got.ID != m.ID {
		t.Errorf("quien la pidió: %v", err)
	}
	if _, err := e.svc.Get(e.ctx, e.caller(e.lector), m.ID); err == nil {
		t.Error("un lector sin relación no la ve")
	} else {
		wantKind(t, err, accounts.KindNotFound)
	}
	if _, err := e.svc.Get(e.ctx, e.caller(e.admin), uuid.New()); err == nil {
		t.Error("una migración que no existe")
	} else {
		wantKind(t, err, accounts.KindNotFound)
	}
	if e.svc.CanSee(e.ctx, authz.Anonymous(), m) {
		t.Error("un anónimo no ve migraciones")
	}
}

func TestSweepBorraLosTokensVencidos(t *testing.T) {
	e := newEnv(t)
	e.gh.token = "tok-x"
	// Con el reloj dos días atrás, el token nace ya vencido.
	e.svc.Now = func() time.Time { return time.Now().Add(-48 * time.Hour) }
	req := e.existing(migrate.PieceLabels)
	req.Token = "tok-x"
	m := e.start(req)
	e.svc.Now = nil
	if len(e.get(m.ID).TokenSealed) == 0 {
		t.Fatal("el token debía estar guardado")
	}
	e.svc.Sweep(e.ctx)
	if s := e.get(m.ID); s.TokenSealed != nil || s.TokenExpiresAt.Valid || s.State != migrate.StQueued {
		t.Errorf("tras el barrido: token %d bytes, estado %s", len(s.TokenSealed), s.State)
	}
}

// ---- proyecto nuevo: el código lo trae la importación ----

func TestProyectoNuevoEsperaALaImportacionDelCodigo(t *testing.T) {
	e := newEnv(t)
	e.gh.token = "tok-codigo"
	req := e.fresh("nuevo", migrate.PieceLabels)
	req.Token = "tok-codigo"
	req.Description = "Lo que venía de GitHub"
	req.Branch = "main"
	m := e.start(req)
	if strings.Join(m.Pieces, ",") != "code,labels" || m.ImportID == nil || m.ProjectID != nil || m.Slug != "nuevo" {
		t.Fatalf("ficha = %+v", m)
	}
	if len(e.code.started) != 1 {
		t.Fatalf("importaciones pedidas: %d", len(e.code.started))
	}
	in := e.code.started[0]
	if in.URL != "https://github.com/acme/app.git" || !in.History || in.Token != "tok-codigo" || in.Name != "nuevo" || in.Branch != "main" || in.Visibility != "private" || in.Org.ID != e.org.ID {
		t.Errorf("pedido de importación = %+v", in)
	}

	// Mientras el código no esté, la migración espera y vuelve a mirar en unos segundos.
	wait := e.run(m.ID)
	if wait < time.Second || wait > 10*time.Second {
		t.Fatalf("espera mientras importa el código: %v", wait)
	}
	if s := e.get(m.ID); s.State != migrate.StRunning || s.ProjectID != nil {
		t.Errorf("migración = %s, proyecto %v", s.State, s.ProjectID)
	}
	if s := e.step(m.ID, "labels"); s.State != migrate.StepPending {
		t.Errorf("las demás piezas esperan al código: %s", s.State)
	}

	// La importación termina y crea el proyecto: la migración lo adopta y sigue con lo demás.
	p, err := e.q.EnsureProject(e.ctx, store.EnsureProjectParams{OrgID: e.org.ID, Slug: "nuevo", Name: "nuevo", JigdProject: "equipo-nuevo", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.q.FinishImport(e.ctx, store.FinishImportParams{ID: *m.ImportID, State: onboarding.StDone, Detail: "Lista", ProjectID: &p.ID}); err != nil {
		t.Fatal(err)
	}
	if wait := e.run(m.ID); wait != 0 {
		t.Fatalf("segunda vuelta: %v", wait)
	}
	d := e.get(m.ID)
	if d.State != migrate.StDone || d.ProjectID == nil || *d.ProjectID != p.ID {
		t.Fatalf("migración = %s (%s), proyecto %v", d.State, d.Error, d.ProjectID)
	}
	if s := e.step(m.ID, "code"); s.State != migrate.StepDone {
		t.Errorf("código = %+v", s)
	}
	if s := e.step(m.ID, "labels"); s.State != migrate.StepDone || s.Total != 3 {
		t.Errorf("etiquetas = %+v", s)
	}
}

func TestSiLaImportacionDelCodigoFallaSeReanudaDondeSeQuedo(t *testing.T) {
	e := newEnv(t)
	m := e.start(e.fresh("fallido", migrate.PieceLabels))
	if _, err := e.q.FinishImport(e.ctx, store.FinishImportParams{ID: *m.ImportID, State: onboarding.StFailed, ErrorCode: "git", Detail: "Falló"}); err != nil {
		t.Fatal(err)
	}
	e.run(m.ID)
	f := e.get(m.ID)
	if f.State != migrate.StFailed || f.ErrorCode != "codigo" || !strings.Contains(f.Error, "Reanuda") {
		t.Fatalf("migración = estado %s, código %q, error %q", f.State, f.ErrorCode, f.Error)
	}
	if _, err := e.svc.Resume(e.ctx, e.caller(e.admin), m.ID, ""); err != nil {
		t.Fatal(err)
	}
	if len(e.code.resumed) != 1 || e.code.resumed[0] != *m.ImportID {
		t.Errorf("debe reanudar también la importación del código: %v", e.code.resumed)
	}
	if e.get(m.ID).State != migrate.StQueued || len(e.enqueue) != 2 {
		t.Errorf("tras reanudar: estado %s, en cola %v", e.get(m.ID).State, e.enqueue)
	}
}

func TestCancelarUnaMigracionNuevaCancelaLaImportacion(t *testing.T) {
	e := newEnv(t)
	m := e.start(e.fresh("cancelado", migrate.PieceLabels))
	if err := e.svc.Cancel(e.ctx, e.caller(e.admin), m.ID); err != nil {
		t.Fatal(err)
	}
	if len(e.code.canceled) != 1 || e.code.canceled[0] != *m.ImportID {
		t.Errorf("importaciones canceladas = %v", e.code.canceled)
	}
	if e.get(m.ID).State != migrate.StCanceled {
		t.Errorf("estado = %s", e.get(m.ID).State)
	}
}

// Cada persona lleva una migración a la vez: otra, aunque sea a otro destino, espera.
func TestUnaMigracionPorPersona(t *testing.T) {
	e := newEnv(t)
	first := e.start(e.existing(migrate.PieceLabels))
	_, err := e.svc.Start(e.ctx, e.caller(e.admin), e.fresh("otro", migrate.PieceCode))
	wantKind(t, err, accounts.KindConflict)
	if err == nil || !strings.Contains(err.Error(), "Ya tienes una migración") {
		t.Fatalf("la segunda de la misma persona: %v", err)
	}
	if err := e.svc.Cancel(e.ctx, e.caller(e.admin), first.ID); err != nil {
		t.Fatal(err)
	}
	e.run(first.ID)
	e.start(e.fresh("otro", migrate.PieceCode))
	// Reanudar tampoco se salta el turno: con otra viva, la que falló espera.
	if _, err := e.q.RequeueMigration(e.ctx, store.RequeueMigrationParams{ID: first.ID}); err == nil {
		t.Fatal("la cancelada no se vuelve a encolar")
	}
	if _, err := e.pool.Exec(e.ctx, `UPDATE migrations SET state = 'failed' WHERE id = $1`, first.ID); err != nil {
		t.Fatal(err)
	}
	_, err = e.svc.Resume(e.ctx, e.caller(e.admin), first.ID, "")
	wantKind(t, err, accounts.KindConflict)
}

// Quien pidió la migración tiene que seguir pudiendo: se vuelve a mirar al reanudar y mientras corre. Si ya no, se para, lo traído
// se queda y se dice el motivo.
func TestMigracionSeParaSiQuienLaPidioYaNoPuede(t *testing.T) {
	disable := func(e *env, u store.User) {
		if err := e.q.SetUserDisabled(e.ctx, store.SetUserDisabledParams{ID: u.ID, DisabledAt: pgtype.Timestamptz{Time: time.Now(), Valid: true}}); err != nil {
			t.Error(err)
		}
	}
	demote := func(e *env, u store.User) {
		if _, err := e.q.RemoveOrgMember(e.ctx, store.RemoveOrgMemberParams{OrgID: e.org.ID, UserID: u.ID}); err != nil {
			t.Error(err)
		}
	}
	for name, tc := range map[string]struct {
		paused bool
		revoke func(*env, store.User)
		why    string
	}{
		"en pausa, cuenta deshabilitada":  {true, disable, "deshabilitada"},
		"en pausa, sin el rol":            {true, demote, "ya no tiene permiso"},
		"en marcha, cuenta deshabilitada": {false, disable, "deshabilitada"},
		"en marcha, sin el rol":           {false, demote, "ya no tiene permiso"},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			who, err := e.q.CreateUser(e.ctx, store.CreateUserParams{Handle: "marta", DisplayName: "Marta"})
			if err != nil {
				t.Fatal(err)
			}
			if err := e.q.UpsertOrgMember(e.ctx, store.UpsertOrgMemberParams{OrgID: e.org.ID, UserID: who.ID, Role: string(authz.RoleOwner)}); err != nil {
				t.Fatal(err)
			}
			m, err := e.svc.Start(e.ctx, e.caller(who), e.existing(migrate.PieceLabels, migrate.PieceMilestones, migrate.PieceIssues))
			if err != nil {
				t.Fatal(err)
			}
			if tc.paused {
				e.gh.setBudget(3)
				if wait := e.run(m.ID); wait == 0 {
					t.Fatal("debía quedar en espera")
				}
				e.gh.setBudget(0)
				tc.revoke(e, who)
			} else {
				done := false
				e.gh.hook = func(path string) {
					if strings.HasSuffix(path, "/milestones") && !done {
						done = true
						tc.revoke(e, who)
					}
				}
			}
			if wait := e.run(m.ID); wait != 0 {
				t.Fatalf("pidió esperar %v", wait)
			}
			got := e.get(m.ID)
			if got.State != migrate.StFailed || got.ErrorCode != "permiso" || !strings.Contains(got.Error, tc.why) || !strings.Contains(got.Error, "se queda") {
				t.Fatalf("migración = %s %q %q", got.State, got.ErrorCode, got.Error)
			}
			if s := e.step(m.ID, "labels"); s.State != migrate.StepDone || s.Created == 0 {
				t.Errorf("lo traído se queda: %+v", s)
			}
			if s := e.step(m.ID, "issues"); s.State == migrate.StepDone {
				t.Errorf("los issues no debían llegar: %+v", s)
			}
		})
	}
}

// «Una por persona» se cuenta sobre todas sus filas, no solo sobre las últimas, y en la organización que sea.
func TestUnaPorPersonaConMuchasFilasEncima(t *testing.T) {
	e := newEnv(t)
	req := e.existing(migrate.PieceLabels)
	set := func(id uuid.UUID, sql string) {
		t.Helper()
		if _, err := e.pool.Exec(e.ctx, sql, id); err != nil {
			t.Fatal(err)
		}
	}
	var old []uuid.UUID
	for range 2 {
		m := e.start(req)
		set(m.ID, `UPDATE migrations SET state = 'failed', created_at = created_at - interval '1 hour' WHERE id = $1`)
		old = append(old, m.ID)
	}
	for range 21 {
		set(e.start(req).ID, `UPDATE migrations SET state = 'canceled' WHERE id = $1`)
	}
	if _, err := e.svc.Resume(e.ctx, e.caller(e.admin), old[0], ""); err != nil {
		t.Fatal(err)
	}
	_, err := e.svc.Resume(e.ctx, e.caller(e.admin), old[1], "")
	wantKind(t, err, accounts.KindConflict)
	if busy, err := e.svc.Busy(rls.WithOrg(context.Background(), uuid.New()), e.admin.ID); err != nil || !busy {
		t.Fatalf("desde otra organización: %v %v", busy, err)
	}
	// Una «en marcha» que ya no mueve nadie no bloquea, y se puede cancelar.
	set(old[0], `UPDATE migrations SET state = 'running', updated_at = now() - interval '13 hours' WHERE id = $1`)
	if busy, err := e.svc.Busy(e.ctx, e.admin.ID); err != nil || busy {
		t.Fatalf("la abandonada: %v %v", busy, err)
	}
	if err := e.svc.Cancel(e.ctx, e.caller(e.admin), old[0]); err != nil {
		t.Fatal(err)
	}
	if got := e.get(old[0]); got.State != migrate.StCanceled {
		t.Fatalf("la abandonada se cierra al cancelar: %s", got.State)
	}
}

// El tope de lo descargado falla la migración (no la da por lista) y reanudar la termina.
func TestElTopeDeDescargaFallaYSeReanuda(t *testing.T) {
	e := newEnv(t)
	m := e.start(e.existing(migrate.PieceLabels, migrate.PieceMilestones))
	before := issueimport.DefaultLimits
	t.Cleanup(func() { issueimport.DefaultLimits = before })
	issueimport.DefaultLimits.Bytes = 1
	e.run(m.ID)
	if got := e.get(m.ID); got.State != migrate.StFailed || got.ErrorCode != "tope" {
		t.Fatalf("%s %q %q", got.State, got.ErrorCode, got.Error)
	}
	if s := e.step(m.ID, "milestones"); s.State == migrate.StepDone {
		t.Fatalf("no debe quedar hecha y vacía: %+v", s)
	}
	issueimport.DefaultLimits = before
	if _, err := e.svc.Resume(e.ctx, e.caller(e.admin), m.ID, ""); err != nil {
		t.Fatal(err)
	}
	e.run(m.ID)
	if got := e.get(m.ID); got.State != migrate.StDone {
		t.Fatalf("reanudada: %s %q", got.State, got.Error)
	}
}

// El plazo de una semana cuenta desde que el trabajo entró en la cola: una reanudada antigua puede volver a esperar.
func TestElPlazoCuentaDesdeQueSeReanuda(t *testing.T) {
	e := newEnv(t)
	m := e.start(e.existing(migrate.PieceLabels, migrate.PieceIssues))
	if _, err := e.pool.Exec(e.ctx, `UPDATE migrations SET created_at = now() - interval '30 days' WHERE id = $1`, m.ID); err != nil {
		t.Fatal(err)
	}
	e.gh.setBudget(1)
	wait, err := e.svc.Run(migrate.WithQueuedAt(rls.WithOrg(e.ctx, e.org.ID), time.Now()), m.ID, false)
	if err != nil || wait == 0 || e.get(m.ID).State != migrate.StWaiting {
		t.Fatalf("debía esperar: %v %v %s", wait, err, e.get(m.ID).State)
	}
}

// Con el puesto de migrar ocupado sigue en cola; las importaciones de issues no lo ocupan.
func TestMigracionHaceColaSinPuesto(t *testing.T) {
	e := newEnv(t)
	m := e.start(e.existing(migrate.PieceLabels))
	_, busy, err := issueimport.Reserve(context.Background(), uuid.New(), 0)
	if err != nil {
		t.Fatal(err)
	}
	e.run(m.ID)
	busy()
	if got := e.get(m.ID); got.State != migrate.StDone {
		t.Fatalf("con una importación procesando: %s %q", got.State, got.Error)
	}
	m = e.start(e.existing(migrate.PieceLabels))
	// Otra migración tiene el puesto y no lo suelta.
	_, free, err := issueimport.ReserveMigration(context.Background(), uuid.New(), 0)
	if err != nil {
		t.Fatal(err)
	}
	e.svc.TurnWait = 100 * time.Millisecond
	wait, err := e.svc.Run(rls.WithOrg(e.ctx, e.org.ID), m.ID, false)
	e.svc.TurnWait = 0
	free()
	if err != nil || wait != time.Minute || e.get(m.ID).State != migrate.StQueued {
		t.Fatalf("debía seguir en cola: %v %v %s", wait, err, e.get(m.ID).State)
	}
	e.run(m.ID)
	if got := e.get(m.ID); got.State != migrate.StDone {
		t.Fatalf("con puesto: %s %q", got.State, got.Error)
	}
}

// Quedarse sin memoria es pasajero: la migración vuelve a la cola y termina cuando la hay.
func TestSinMemoriaLaMigracionVuelveALaCola(t *testing.T) {
	e := newEnv(t)
	m := e.start(e.existing(migrate.PieceLabels))
	before := tope.Heavy.Total()
	t.Cleanup(func() { tope.Heavy.SetTotal(before) })
	e.gh.hook = func(string) { tope.Heavy.SetTotal(1 << 20) }
	wait, err := e.svc.Run(rls.WithOrg(e.ctx, e.org.ID), m.ID, false)
	if err != nil || wait != time.Minute {
		t.Fatalf("debía repetirse: %v %v %s %q", wait, err, e.get(m.ID).State, e.get(m.ID).Error)
	}
	e.gh.hook = nil
	tope.Heavy.SetTotal(before)
	e.run(m.ID)
	if got := e.get(m.ID); got.State != migrate.StDone {
		t.Fatalf("con memoria: %s %q", got.State, got.Error)
	}
}

// La falta de memoria no la tiene viva para siempre: pasada una semana falla.
func TestSinMemoriaUnaSemanaLaMigracionFalla(t *testing.T) {
	e := newEnv(t)
	m := e.start(e.existing(migrate.PieceLabels))
	before := tope.Heavy.Total()
	t.Cleanup(func() { tope.Heavy.SetTotal(before) })
	e.gh.hook = func(string) { tope.Heavy.SetTotal(1 << 20) }
	e.svc.Now = func() time.Time { return time.Now().Add(8 * 24 * time.Hour) }
	e.run(m.ID)
	if got := e.get(m.ID); got.State != migrate.StFailed || got.ErrorCode != "plazo" || !strings.Contains(got.Error, "sin memoria") {
		t.Fatalf("debía rendirse: %s %q %q", got.State, got.ErrorCode, got.Error)
	}
}
