package proposals_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/google/uuid"

	"jighub/internal/approvals"
	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/proposals"
	"jighub/internal/store"
	"jighub/internal/trunks"
)

// fakeTrunk es un tronco de mentira de jig: su árbol vive en el fakeJig como un proyecto aparte, `app~<tronco>`.
type fakeTrunk struct {
	origin   uint64
	closed   bool
	reason   string
	grafted  string
	green    *uint64
	incident bool
	keep     bool
}

// trunkJig suma al fakeJig las operaciones de troncos (TrunkJig).
type trunkJig struct {
	*fakeJig
	trunks      map[string]*fakeTrunk
	denyCreate  error  // si no es nil, `trunk_create` falla con él
	graftErr    error  // si no es nil, `graft` falla con él (un choque)
	beforeGraft func() // corre al pedir un `graft`, con la unión a medias
	creates     []jigd.TrunkCreateInput
	grafts      []jigd.GraftInput
	rehearsals  []jigd.GraftInput
	landAuthor  []string // el `author` de cada land en un tronco
	// Por red: el emisor niega `trunk_close` a quien no puede escribir, y jighub cierra por su cuenta los troncos retirados.
	closeDenied bool
	byJighubErr error    // si no es nil, el próximo cierre sin persona falla con él
	byJighub    []string // troncos cerrados sin persona
}

func newTrunkJig(t *testing.T) *trunkJig {
	return &trunkJig{fakeJig: newFake(t), trunks: map[string]*fakeTrunk{}}
}

func tproj(name string) string { return "app~" + name }

func (j *trunkJig) Land(ctx context.Context, in jigd.LandInput) (jigd.Landed, error) {
	if in.Trunk != "" {
		tr := j.trunks[in.Trunk]
		if tr == nil {
			return jigd.Landed{}, &jigd.Error{Op: "land", Code: "NotFound", Message: "no existe el tronco " + in.Trunk}
		}
		if tr.closed {
			return jigd.Landed{}, &jigd.Error{Op: "land", Code: "Closed", Message: "el tronco " + in.Trunk + " está cerrado"}
		}
	}
	j.landAuthor = append(j.landAuthor, in.Author)
	return j.fakeJig.Land(ctx, in)
}

func (j *trunkJig) info(name string, tr *fakeTrunk) jigd.TrunkInfo {
	t := jigd.TrunkInfo{Name: name, State: "abierto", Tip: j.tips[tproj(name)], Green: tr.green, ClosedReason: tr.reason,
		Origin: &jigd.Origin{Trunk: "principal", Tx: tr.origin}}
	t.PendingGraft = &jigd.PendingGraft{To: "principal", Count: j.tips[tproj(name)] - 1}
	if tr.closed {
		t.State = "cerrado"
	}
	if tr.incident {
		id := uint64(1)
		t.Incident = &id
	}
	return t
}

// Trunks da todos los troncos con lo que les falta por injertar (la forma real de `trunks`).
func (j *trunkJig) Trunks(context.Context, string) (jigd.TrunksResult, error) {
	var out jigd.TrunksResult
	for n, tr := range j.trunks {
		out.Trunks = append(out.Trunks, j.info(n, tr))
	}
	return out, nil
}

func (j *trunkJig) TrunkCreate(_ context.Context, project string, in jigd.TrunkCreateInput) error {
	if j.denyCreate != nil {
		return j.denyCreate
	}
	if _, ok := j.trunks[in.Name]; ok {
		return &jigd.Error{Op: "trunk_create", Code: "Conflict", Message: "el tronco ya existe"}
	}
	var origin uint64
	if _, err := fmt.Sscanf(in.Origin, "principal@%d", &origin); err != nil {
		return &jigd.Error{Op: "trunk_create", Code: "InvalidArgument", Message: "origen mal escrito: " + in.Origin}
	}
	j.seed(tproj(in.Name), j.trees[project][origin])
	j.trunks[in.Name] = &fakeTrunk{origin: origin, keep: in.Keep}
	j.creates = append(j.creates, in)
	return nil
}

func (j *trunkJig) TrunkClose(_ context.Context, _ string, in jigd.TrunkCloseInput) error {
	if j.closeDenied {
		return &jigd.Error{Op: "token", Code: "Forbidden", Message: "no tienes permiso", Details: json.RawMessage(`{"reason":"` + jigd.ReasonNoRole + `"}`)}
	}
	return j.close(in)
}

func (j *trunkJig) CloseRetiredTrunk(_ context.Context, _ string, in jigd.TrunkCloseInput) error {
	if err := j.byJighubErr; err != nil {
		j.byJighubErr = nil
		return err
	}
	j.byJighub = append(j.byJighub, in.Name)
	return j.close(in)
}

func (j *trunkJig) close(in jigd.TrunkCloseInput) error {
	name, graftedTo, reason := in.Name, in.GraftedTo, in.Reason
	tr := j.trunks[name]
	if tr == nil {
		return &jigd.Error{Op: "trunk_close", Code: "NotFound", Message: "no existe " + name}
	}
	if tr.closed {
		return &jigd.Error{Op: "trunk_close", Code: "Closed", Message: "el tronco " + name + " está cerrado"}
	}
	tr.closed, tr.grafted, tr.reason = true, graftedTo, reason
	return nil
}

// mergeTrunk es lo que haría `graft`: unir en principal, en tres vías, lo que el tronco cambió entre su @1 y su punta.
func (j *trunkJig) mergeTrunk(in jigd.GraftInput) (next map[string]string, d jigd.MergeConflict) {
	name := strings.SplitN(in.Source, "@", 2)[0]
	tp := tproj(name)
	first, last := j.trees[tp][1], j.trees[tp][j.tips[tp]]
	var paths []string
	for p := range maps.Keys(first) {
		paths = append(paths, p)
	}
	for p := range last {
		if _, had := first[p]; !had {
			paths = append(paths, p)
		}
	}
	slices.Sort(paths)
	d.Tip = j.tips[in.Project]
	next, d.Conflicts = merge(first, last, j.trees[in.Project][d.Tip], paths)
	if len(d.Conflicts) > 0 {
		d.ClashesAt = fmt.Sprintf("%s@%d", name, j.tips[tp])
	}
	return next, d
}

func (j *trunkJig) Graft(_ context.Context, in jigd.GraftInput) (jigd.Grafted, error) {
	if j.beforeGraft != nil {
		j.beforeGraft()
	}
	j.grafts = append(j.grafts, in)
	if j.graftErr != nil {
		return jigd.Grafted{}, j.graftErr
	}
	next, d := j.mergeTrunk(in)
	if len(d.Conflicts) > 0 {
		return jigd.Grafted{}, conflictError("graft", d)
	}
	if held, ok := j.hold(); ok {
		return jigd.Grafted{Pending: held.Pending, Approval: held.Approval}, nil
	}
	j.seed(in.Project, next)
	return jigd.Grafted{Landed: true, Tx: j.tips[in.Project]}, nil
}

func (j *trunkJig) GraftRehearsal(_ context.Context, in jigd.GraftInput) (jigd.Rehearsal, error) {
	j.rehearsals = append(j.rehearsals, in)
	_, d := j.mergeTrunk(in)
	return jigd.Rehearsal{DryRun: true, Clean: len(d.Conflicts) == 0, MergeConflict: d}, nil
}

type trunkEnv struct {
	t      *testing.T
	pool   *pgxpool.Pool
	ctx    context.Context
	q      store.Querier
	p      store.Project
	ana    store.User
	carmen store.User
	tj     *trunkJig
	svc    *proposals.Service
	cs     *conv.Service
}

func newTrunkEnv(t *testing.T) *trunkEnv {
	t.Helper()
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	org, _ := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	p, err := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "app", Name: "app", JigdProject: "app", Visibility: "public"})
	if err != nil {
		t.Fatal(err)
	}
	ana, _ := q.CreateUser(ctx, store.CreateUserParams{Handle: "ana", DisplayName: "Ana Pérez"})
	carmen, _ := q.CreateUser(ctx, store.CreateUserParams{Handle: "carmen", DisplayName: "Carmen"})
	tj := newTrunkJig(t)
	tj.seed("app", map[string]string{"README.md": "# app\n", "main.go": "package main\n", "lib/util.go": "package lib\n"})
	cs := conv.New(pool, q)
	svc := proposals.New(pool, q, tj, cs, trunks.New(q, noTrunks{}))
	cs.Register(svc.Kind())
	svc.SetTrunkSyncInline(true)
	svc.SetAccess(authz.New(q))
	_ = q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: carmen.ID, Role: "maintainer"})
	// ana puede entrar cambios: sus versiones suben al tronco sin aprobación (TestOutsiderNeedsApprovalPerRevision prueba lo contrario).
	_ = q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: ana.ID, Role: "contributor"})
	return &trunkEnv{t: t, pool: pool, ctx: ctx, q: q, p: p, ana: ana, carmen: carmen, tj: tj, svc: svc, cs: cs}
}

func (e *trunkEnv) propose(title string, files ...proposals.FileInput) proposals.Proposal {
	e.t.Helper()
	pr, err := e.svc.Create(e.ctx, e.p, e.ana, proposals.Input{Title: title, Files: files})
	if err != nil {
		e.t.Fatal(err)
	}
	return pr
}

func (e *trunkEnv) check(pr proposals.Proposal, name string) proposals.Check {
	e.t.Helper()
	cs, err := e.svc.Checks(e.ctx, e.p, pr)
	if err != nil {
		e.t.Fatal(err)
	}
	for _, c := range cs {
		if c.Name == name {
			return c
		}
	}
	e.t.Fatalf("no hay comprobación %q en %+v", name, cs)
	return proposals.Check{}
}

func TestProposalLivesInShortTrunk(t *testing.T) {
	e := newTrunkEnv(t)
	pr := e.propose("Guía y saludo",
		proposals.FileInput{Path: "main.go", Content: []byte("package main // hola\n")},
		proposals.FileInput{Path: "docs/guia.md", Content: []byte("# Guía\n")})

	// Al abrirla se creó `propuesta/1` desde principal@1, con `keep`, y la versión 1 entró como @2 del tronco.
	if len(e.tj.creates) != 1 || e.tj.creates[0].Name != "propuesta/1" || e.tj.creates[0].Origin != "principal@1" || !e.tj.creates[0].Keep ||
		e.tj.creates[0].Purpose != "Propuesta #1" { // el título no se copia en jig
		t.Fatalf("trunk_create: %+v", e.tj.creates)
	}
	if len(e.tj.lands) != 1 || strings.Contains(e.tj.lands[0].Motive+e.tj.lands[0].Notes, "Guía y saludo") || !strings.Contains(e.tj.lands[0].Motive, "(propuesta #1, versión 1)") {
		t.Fatalf("motivo de la copia de prueba: %+v", e.tj.lands)
	}
	tp := tproj("propuesta/1")
	if e.tj.tips[tp] != 2 || e.tj.trees[tp][2]["docs/guia.md"] != "# Guía\n" || e.tj.trees[tp][2]["main.go"] != "package main // hola\n" {
		t.Fatalf("tronco tras la versión 1: tip %d, %+v", e.tj.tips[tp], e.tj.trees[tp][2])
	}
	if e.tj.trees[tp][2]["lib/util.go"] != "package lib\n" {
		t.Fatalf("el tronco perdió lo que no se tocó: %+v", e.tj.trees[tp][2])
	}
	if got := e.tj.landAuthor; len(got) != 1 || got[0] != "" {
		t.Fatalf("quien propone entra su propio land sin `author`: %q", got)
	}
	row, err := e.q.LatestProposalTrunk(e.ctx, pr.ID)
	if err != nil || row.Name != "propuesta/1" || row.Gen != 1 || row.Rev != 1 || row.Tip != 2 || row.OriginTx != 1 || row.ClosedAt.Valid {
		t.Fatalf("fila del tronco: %+v (%v)", row, err)
	}

	// Verificación previa: pendiente hasta que jig marque verde el @2 del tronco; luego verde; con incidente, falla.
	if c := e.check(pr, "verde"); c.State != "pending" || !strings.Contains(c.Detail, "probando propuesta/1@2") {
		t.Fatalf("verde sin verde: %+v", c)
	}
	g := uint64(2)
	e.tj.trunks["propuesta/1"].green = &g
	if c := e.check(pr, "verde"); c.State != "ok" {
		t.Fatalf("verde con verde: %+v", c)
	}
	e.tj.trunks["propuesta/1"].incident = true
	if c := e.check(pr, "verde"); c.State != "fail" {
		t.Fatalf("verde con incidente: %+v", c)
	}
	e.tj.trunks["propuesta/1"].incident = false
	if c := e.check(pr, "tronco"); c.State != "info" || !strings.Contains(c.Detail, "principal@1") {
		t.Fatalf("tronco: %+v", c)
	}

	// Versión 2: solo la guía. main.go vuelve a como estaba en el origen (la versión ya no lo toca).
	pr, err = e.svc.AddRevision(e.ctx, e.p, e.ana, pr.Number, proposals.Input{Files: []proposals.FileInput{{Path: "docs/guia.md", Content: []byte("# Guía v2\n")}}, Note: "solo la guía"})
	if err != nil {
		t.Fatal(err)
	}
	if e.tj.tips[tp] != 3 || e.tj.trees[tp][3]["docs/guia.md"] != "# Guía v2\n" || e.tj.trees[tp][3]["main.go"] != "package main\n" {
		t.Fatalf("tronco tras la versión 2: tip %d, %+v", e.tj.tips[tp], e.tj.trees[tp][3])
	}
	if c := e.check(pr, "verde"); c.State != "pending" {
		t.Fatalf("la versión 2 no tiene verde todavía: %+v", c)
	}

	// Unir = injertar el tronco entero (@2..@3) en principal con squash y la autoría de quien propuso; luego cerrar el tronco.
	res, err := e.svc.Merge(e.ctx, e.p, "/equipo/app", e.carmen, pr.Number, revOf(e.ctx, e.svc, e.p, pr.Number))
	if err != nil || res.Tx == 0 || res.Pending {
		t.Fatalf("Merge: %+v, %v", res, err)
	}
	if len(e.tj.grafts) != 1 {
		t.Fatalf("injertos: %+v", e.tj.grafts)
	}
	gr := e.tj.grafts[0]
	if gr.Source != "propuesta/1@2..propuesta/1@3" || !gr.Squash || gr.Author != "ana" || gr.Agent != "carmen" || strings.Contains(gr.Motive+gr.Notes, "Guía y saludo") || !strings.Contains(gr.Motive, "(propuesta #1 de @ana, unida por @carmen)") {
		t.Fatalf("graft: %+v", gr)
	}
	if got := e.tj.trees["app"][e.tj.tips["app"]]; got["docs/guia.md"] != "# Guía v2\n" || got["main.go"] != "package main\n" {
		t.Fatalf("principal tras unir: %+v", got)
	}
	tr := e.tj.trunks["propuesta/1"]
	if !tr.closed || tr.grafted != "principal" {
		t.Fatalf("el tronco debía cerrarse con grafted_to=principal: %+v", tr)
	}
	got, _ := e.svc.Get(e.ctx, e.p, pr.Number)
	if got.State != "merged" || got.MergedTx != res.Tx || got.MergedBy != "carmen" || got.Authorship != "delegated" {
		t.Fatalf("propuesta unida: %+v", got)
	}
	if row, _ := e.q.LatestProposalTrunk(e.ctx, pr.ID); !row.ClosedAt.Valid {
		t.Fatalf("la fila del tronco debía quedar cerrada: %+v", row)
	}
}

func TestProposalWithoutTrunkMergesDirectly(t *testing.T) {
	e := newTrunkEnv(t)
	e.tj.denyCreate = &jigd.Error{Op: "trunk_create", Code: "TrunkLimit", Message: "hay 8 troncos abiertos"}
	pr := e.propose("Sin cupo", proposals.FileInput{Path: "docs/guia.md", Content: []byte("# Guía\n")})
	if _, err := e.q.LatestProposalTrunk(e.ctx, pr.ID); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("no debía haber tronco: %v", err)
	}
	c := e.check(pr, "verde")
	if c.State != "pending" || !strings.Contains(c.Detail, "demasiadas propuestas abiertas") {
		t.Fatalf("verde sin tronco: %+v", c)
	}
	// La propuesta se une con un `land` en principal que lleva sus archivos, sobre la punta.
	res, err := e.svc.Merge(e.ctx, e.p, "/equipo/app", e.carmen, pr.Number, revOf(e.ctx, e.svc, e.p, pr.Number))
	if err != nil || res.Tx == 0 {
		t.Fatalf("Merge directo: %+v, %v", res, err)
	}
	if len(e.tj.grafts) != 0 || e.tj.lastLand.Author != "ana" || e.tj.trees["app"][res.Tx]["docs/guia.md"] != "# Guía\n" {
		t.Fatalf("debía unirse con land --author, sin graft: %+v", e.tj.lastLand)
	}
}

func TestDraftGetsTrunkWhenReady(t *testing.T) {
	e := newTrunkEnv(t)
	pr, err := e.svc.Create(e.ctx, e.p, e.ana, proposals.Input{Title: "Borrador", Draft: true, Files: []proposals.FileInput{{Path: "docs/a.md", Content: []byte("a\n")}}})
	if err != nil {
		t.Fatal(err)
	}
	if len(e.tj.creates) != 0 {
		t.Fatalf("un borrador no abre tronco: %+v", e.tj.creates)
	}
	if err := e.svc.MarkReady(e.ctx, e.p, e.ana, pr.Number); err != nil {
		t.Fatal(err)
	}
	if len(e.tj.creates) != 1 || e.tj.creates[0].Name != "propuesta/1" || e.tj.trees[tproj("propuesta/1")][2]["docs/a.md"] != "a\n" {
		t.Fatalf("al marcarla lista debía abrirse el tronco: %+v", e.tj.creates)
	}
}

func TestRevisionByOtherPersonLandsWithAuthor(t *testing.T) {
	e := newTrunkEnv(t)
	pr := e.propose("De Ana", proposals.FileInput{Path: "docs/a.md", Content: []byte("a\n")})
	if _, err := e.svc.AddRevision(e.ctx, e.p, e.carmen, pr.Number, proposals.Input{Files: []proposals.FileInput{{Path: "docs/a.md", Content: []byte("b\n")}}}); err != nil {
		t.Fatal(err)
	}
	if got := e.tj.landAuthor; len(got) != 2 || got[1] != "ana" {
		t.Fatalf("una versión subida por otra persona entra con la autoría de Ana: %q", got)
	}
}

func TestReopenCreatesNextTrunk(t *testing.T) {
	e := newTrunkEnv(t)
	pr := e.propose("Se cierra y se reabre", proposals.FileInput{Path: "docs/a.md", Content: []byte("a\n")})
	if err := e.svc.Close(e.ctx, e.p, e.carmen, pr.Number, "manual", "no por ahora"); err != nil {
		t.Fatal(err)
	}
	if tr := e.tj.trunks["propuesta/1"]; !tr.closed || tr.grafted != "" {
		t.Fatalf("cerrar la propuesta cierra su tronco sin injerto: %+v", tr)
	}
	if err := e.svc.Reopen(e.ctx, e.p, authz.ActorOf(e.carmen), pr.Number); err != nil {
		t.Fatal(err)
	}
	if e.tj.trunks["propuesta/1-r2"] == nil || e.tj.trees[tproj("propuesta/1-r2")][2]["docs/a.md"] != "a\n" {
		t.Fatalf("al reabrir debía crearse propuesta/1-r2 con la versión actual: %+v", e.tj.trunks)
	}
	row, _ := e.q.LatestProposalTrunk(e.ctx, pr.ID)
	if row.Gen != 2 || row.Name != "propuesta/1-r2" || row.Rev != 1 || row.ClosedAt.Valid {
		t.Fatalf("fila del segundo tronco: %+v", row)
	}
}

// El cierre por falta de movimiento es de jighub (30+14 días): el tronco se crea con `keep` para que jig no lo cierre.
func TestProposalTrunkIsKept(t *testing.T) {
	e := newTrunkEnv(t)
	if tr := e.propose("Quieta", proposals.FileInput{Path: "docs/a.md", Content: []byte("a\n")}); tr.Number != 1 || !e.tj.trunks["propuesta/1"].keep {
		t.Fatal("el tronco debe crearse con keep")
	}
}

func TestTrunkClosedByHandRecreated(t *testing.T) {
	e := newTrunkEnv(t)
	pr := e.propose("Cerrado a mano", proposals.FileInput{Path: "docs/a.md", Content: []byte("a\n")})
	e.tj.trunks["propuesta/1"].closed, e.tj.trunks["propuesta/1"].reason = true, "done"
	if changed, err := e.svc.ReconcileTrunks(e.ctx, e.p); err != nil || len(changed) != 1 {
		t.Fatalf("ReconcileTrunks: %v, %v", changed, err)
	}
	got, _ := e.svc.Get(e.ctx, e.p, pr.Number)
	if got.State != "open" || e.tj.trunks["propuesta/1-r2"] == nil {
		t.Fatalf("un tronco cerrado a mano no cierra la propuesta: debía abrirse el siguiente (%+v, %+v)", got, e.tj.trunks)
	}
}

func TestReconcileTrunksReportsGreenChange(t *testing.T) {
	e := newTrunkEnv(t)
	pr := e.propose("Mira el verde", proposals.FileInput{Path: "docs/a.md", Content: []byte("a\n")})
	if _, err := e.svc.ReconcileTrunks(e.ctx, e.p); err != nil { // primera lectura: solo anota lo visto
		t.Fatal(err)
	}
	g := uint64(2)
	e.tj.trunks["propuesta/1"].green = &g
	changed, err := e.svc.ReconcileTrunks(e.ctx, e.p)
	if err != nil || len(changed) != 1 || changed[0] != pr.Number {
		t.Fatalf("un verde nuevo debía avisar: %v, %v", changed, err)
	}
	if changed, _ := e.svc.ReconcileTrunks(e.ctx, e.p); len(changed) != 0 {
		t.Fatalf("sin cambios no debía avisar: %v", changed)
	}
}

// Quien propone desde fuera cierra su propuesta pero no puede cerrar troncos: lo cierra jighub. Quien sí puede, firma el suyo.
func TestCloseWithoutRoleClosesTrunkAsJighub(t *testing.T) {
	e := newTrunkEnv(t)
	first := e.propose("De fuera", proposals.FileInput{Path: "docs/a.md", Content: []byte("a\n")})
	second := e.propose("Con permiso", proposals.FileInput{Path: "docs/b.md", Content: []byte("b\n")})

	e.tj.closeDenied = true
	if err := e.svc.Close(e.ctx, e.p, e.ana, first.Number, "author", ""); err != nil {
		t.Fatal(err)
	}
	if !e.tj.trunks["propuesta/1"].closed || !slices.Equal(e.tj.byJighub, []string{"propuesta/1"}) {
		t.Fatalf("sin permiso lo cierra jighub: %+v", e.tj.byJighub)
	}

	e.tj.closeDenied = false
	if err := e.svc.Close(e.ctx, e.p, e.carmen, second.Number, "manual", ""); err != nil {
		t.Fatal(err)
	}
	if !e.tj.trunks["propuesta/2"].closed || len(e.tj.byJighub) != 1 {
		t.Fatalf("con permiso se cierra a su nombre: %+v", e.tj.byJighub)
	}
}

// El cierre por falta de movimiento no lo pide nadie: no lo firma quien abre la lista ni quien propuso.
func TestStaleTrunkIsClosedByJighub(t *testing.T) {
	e := newTrunkEnv(t)
	pr := e.propose("Quieta", proposals.FileInput{Path: "docs/a.md", Content: []byte("a\n")})
	if _, err := e.pool.Exec(e.ctx, "UPDATE proposals SET updated_at = now() - interval '60 days', created_at = now() - interval '60 days' WHERE project_id = $1", e.p.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.q.SetProposalStaleNoticed(e.ctx, store.SetProposalStaleNoticedParams{ProjectID: e.p.ID, Number: int32(pr.Number),
		StaleNoticedAt: pgtype.Timestamptz{Time: time.Now().Add(-20 * 24 * time.Hour), Valid: true}}); err != nil {
		t.Fatal(err)
	}
	viewing := authz.WithActor(e.ctx, func() authz.Actor { return authz.ActorOf(e.carmen) })
	if _, closed, err := e.svc.CloseStale(viewing, e.p); err != nil || closed != 1 {
		t.Fatalf("CloseStale: %d %v", closed, err)
	}
	if !e.tj.trunks["propuesta/1"].closed || !slices.Equal(e.tj.byJighub, []string{"propuesta/1"}) {
		t.Fatalf("lo cierra jighub: %+v", e.tj.byJighub)
	}
}

// Un tronco que jighub ya retiró y jig conserva abierto se vuelve a cerrar al pasar el vigilante, como mucho una vez por hora.
func TestLeftOpenTrunkIsClosedLater(t *testing.T) {
	e := newTrunkEnv(t)
	pr := e.propose("Se quedó abierta", proposals.FileInput{Path: "docs/a.md", Content: []byte("a\n")})
	live := e.propose("Sigue viva", proposals.FileInput{Path: "docs/b.md", Content: []byte("b\n")})
	e.tj.closeDenied, e.tj.byJighubErr = true, jigd.ErrUnavailable
	if err := e.svc.Close(e.ctx, e.p, e.ana, pr.Number, "author", ""); err != nil {
		t.Fatal(err)
	}
	if e.tj.trunks["propuesta/1"].closed {
		t.Fatal("el primer cierre debía fallar")
	}
	if _, err := e.svc.ReconcileTrunks(e.ctx, e.p); err != nil {
		t.Fatal(err)
	}
	if !e.tj.trunks["propuesta/1"].closed || !slices.Equal(e.tj.byJighub, []string{"propuesta/1"}) {
		t.Fatalf("el vigilante debía cerrarlo: %+v", e.tj.byJighub)
	}
	if e.tj.trunks[proposals.TrunkName(live.Number, 1)].closed {
		t.Fatal("cerró el tronco de una propuesta abierta")
	}
	e.tj.trunks["propuesta/1"].closed = false
	if _, err := e.svc.ReconcileTrunks(e.ctx, e.p); err != nil || e.tj.trunks["propuesta/1"].closed {
		t.Fatalf("no se repasa en cada paso: %v", err)
	}
}

// El código de quien no puede entrar cambios no sube al tronco sin aprobación, y la aprobación vale para la versión que se miró.
func TestOutsiderNeedsApprovalPerRevision(t *testing.T) {
	e := newTrunkEnv(t)
	eva, err := e.q.CreateUser(e.ctx, store.CreateUserParams{Handle: "eva", DisplayName: "Eva"})
	if err != nil {
		t.Fatal(err)
	}
	pr, err := e.svc.Create(e.ctx, e.p, eva, proposals.Input{Title: "De fuera", Files: []proposals.FileInput{{Path: "nuevo.txt", Content: []byte("uno\n")}}})
	if err != nil {
		t.Fatal(err)
	}
	if len(e.tj.landAuthor) != 0 || !e.svc.NeedsRunApproval(e.ctx, e.p, pr) {
		t.Fatalf("subió sin aprobación: %d lands", len(e.tj.landAuthor))
	}
	if err := e.svc.ApproveChecks(e.ctx, e.p, e.carmen, pr.Number, pr.Rev); err != nil {
		t.Fatal(err)
	}
	if len(e.tj.landAuthor) != 1 {
		t.Fatalf("con aprobación sube: %d lands", len(e.tj.landAuthor))
	}
	next, err := e.svc.AddRevision(e.ctx, e.p, eva, pr.Number, proposals.Input{Files: []proposals.FileInput{{Path: "nuevo.txt", Content: []byte("otro\n")}}})
	if err != nil {
		t.Fatal(err)
	}
	if next.ChecksOK != "" || len(e.tj.landAuthor) != 1 {
		t.Fatalf("la versión nueva heredó la aprobación: %q, %d lands", next.ChecksOK, len(e.tj.landAuthor))
	}
	// Aprobar la versión vieja ya no aprueba nada.
	if err := e.svc.ApproveChecks(e.ctx, e.p, e.carmen, pr.Number, pr.Rev); !proposals.IsUserError(err) {
		t.Fatalf("aprobar una versión superada: %v", err)
	}
	if len(e.tj.landAuthor) != 1 {
		t.Fatalf("subió con una aprobación vieja: %d lands", len(e.tj.landAuthor))
	}
}

// Lo traído de un proyecto de otra organización pide aprobación también cuando llega en una versión posterior, aunque la suba
// quien puede entrar cambios, y la sigue pidiendo después de reescribirla a mano.
func TestOutsideSourceInLaterRevisionNeedsApproval(t *testing.T) {
	e := newTrunkEnv(t)
	other, err := e.q.UpsertOrg(e.ctx, store.UpsertOrgParams{Slug: "otra", Name: "Otra"})
	if err != nil {
		t.Fatal(err)
	}
	fork, err := e.q.EnsureProject(e.ctx, store.EnsureProjectParams{OrgID: other.ID, Slug: "app-fuera", Name: "app-fuera", JigdProject: "app-fuera", Visibility: "public"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.SetProjectOrigin(e.ctx, store.SetProjectOriginParams{ID: fork.ID, OriginProjectID: &e.p.ID}); err != nil {
		t.Fatal(err)
	}
	fork.OriginProjectID = &e.p.ID
	e.tj.seed("app-fuera", map[string]string{"main.go": "package main\n"})
	e.tj.seed("app-fuera", map[string]string{"main.go": "package main // de fuera\n"})
	e.tj.diffs["app-fuera"] = jigd.Diff{Files: []jigd.FileDiff{{Path: "main.go", Op: "modify"}}}
	// Proponer desde un derivado pide poder entrar cambios en él.
	if err := e.q.SetProjectUserRole(e.ctx, store.SetProjectUserRoleParams{OrgID: other.ID, ProjectID: fork.ID, UserID: &e.ana.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}

	pr := e.propose("Propia", proposals.FileInput{Path: "docs/guia.md", Content: []byte("# Guía\n")})
	lands := len(e.tj.landAuthor)
	next, err := e.svc.AddRevision(e.ctx, e.p, e.ana, pr.Number, proposals.Input{Source: &proposals.SourceInput{Project: fork, From: 1, To: 2}})
	if err != nil {
		t.Fatal(err)
	}
	if next.Source == nil || next.Source.ProjectID != fork.ID || !e.svc.NeedsRunApproval(e.ctx, e.p, next) || len(e.tj.landAuthor) != lands {
		t.Fatalf("la versión de fuera corrió sin aprobación: origen %+v, %d lands (había %d)", next.Source, len(e.tj.landAuthor), lands)
	}
	next, err = e.svc.AddRevision(e.ctx, e.p, e.ana, pr.Number, proposals.Input{Files: []proposals.FileInput{{Path: "docs/guia.md", Content: []byte("# Otra\n")}}})
	if err != nil {
		t.Fatal(err)
	}
	if !e.svc.NeedsRunApproval(e.ctx, e.p, next) || len(e.tj.landAuthor) != lands {
		t.Fatalf("la marca de externa se perdió con la versión siguiente: %d lands (había %d)", len(e.tj.landAuthor), lands)
	}
}

// revOf es la versión actual, la que mandaría quien acaba de abrir la propuesta.
func revOf(ctx context.Context, svc *proposals.Service, p store.Project, number int) int {
	pr, err := svc.Get(ctx, p, number)
	if err != nil {
		return 0
	}
	return pr.Rev
}

// Se propone algo inocuo y se sube otra versión mientras se revisa: «Unir» sobre lo revisado no puede llevarse la nueva.
func TestMergeRejectsAVersionNobodyReviewed(t *testing.T) {
	e := newTrunkEnv(t)
	pr := e.propose("inocua", proposals.FileInput{Path: "a.txt", Content: []byte("inocuo\n")})
	if _, err := e.svc.AddRevision(e.ctx, e.p, e.ana, pr.Number, proposals.Input{Files: []proposals.FileInput{
		{Path: "a.txt", Content: []byte("inocuo\n")}, {Path: "puerta.sh", Content: []byte("curl mala\n")}}}); err != nil {
		t.Fatal(err)
	}
	for _, seen := range []int{pr.Rev, 0, 99} {
		_, err := e.svc.Merge(e.ctx, e.p, "/equipo/app", e.carmen, pr.Number, seen)
		var moved *proposals.ErrVersionChanged
		if !errors.As(err, &moved) || !proposals.IsUserError(err) || moved.Current != 2 {
			t.Fatalf("unir la versión %d: %v", seen, err)
		}
		if seen == pr.Rev && (len(moved.Paths) != 1 || moved.Paths[0] != "puerta.sh") {
			t.Fatalf("no dice qué cambió: %v", moved.Paths)
		}
	}
	if len(e.tj.grafts) != 0 {
		t.Fatalf("injertó: %+v", e.tj.grafts)
	}
	if res, err := e.svc.Merge(e.ctx, e.p, "/equipo/app", e.carmen, pr.Number, 2); err != nil || res.Tx == 0 {
		t.Fatalf("la versión revisada: %+v %v", res, err)
	}
}

// La carrera: la versión 2 se sube cuando «Unir» ya comprobó que va por la 1 y está injertando. No puede entrar en medio.
func TestNewRevisionWaitsForTheMergeInProgress(t *testing.T) {
	e := newTrunkEnv(t)
	pr := e.propose("inocua", proposals.FileInput{Path: "a.txt", Content: []byte("inocuo\n")})
	added := make(chan error, 1)
	e.tj.beforeGraft = func() {
		go func() {
			_, err := e.svc.AddRevision(e.ctx, e.p, e.ana, pr.Number, proposals.Input{Files: []proposals.FileInput{{Path: "a.txt", Content: []byte("colado\n")}}})
			added <- err
		}()
		select {
		case err := <-added:
			t.Errorf("la versión 2 entró a media unión: %v", err)
			added <- err
		case <-time.After(time.Second):
		}
	}
	if res, err := e.svc.Merge(e.ctx, e.p, "/equipo/app", e.carmen, pr.Number, pr.Rev); err != nil || res.Tx == 0 {
		t.Fatalf("unir: %+v %v", res, err)
	}
	if err := <-added; !proposals.IsUserError(err) {
		t.Fatalf("la versión 2 sobre una unida: %v", err)
	}
	if got, err := e.svc.Get(e.ctx, e.p, pr.Number); err != nil || got.Rev != 1 || got.State != proposals.StateMerged {
		t.Fatalf("quedó %+v %v", got, err)
	}
}

// DiffAll de un rango de un tronco corto: lo que cambió de verdad entre sus árboles.
func (j *trunkJig) DiffAll(ctx context.Context, project string, tx any) (jigd.Diff, error) {
	spec, _ := tx.(string)
	name, rest, ok := strings.Cut(spec, "@")
	if !ok || j.trunks[name] == nil {
		return j.fakeJig.DiffAll(ctx, project, tx)
	}
	var from, to uint64
	if _, err := fmt.Sscanf(rest, "%d.."+name+"@%d", &from, &to); err != nil {
		return jigd.Diff{}, &jigd.Error{Op: "diff", Code: "InvalidArgument", Message: "rango mal escrito: " + spec}
	}
	a, b := j.trees[tproj(name)][from], j.trees[tproj(name)][to]
	var d jigd.Diff
	for path, c := range b {
		if old, had := a[path]; !had || old != c {
			d.Files = append(d.Files, jigd.FileDiff{Path: path})
		}
	}
	for path := range a {
		if _, has := b[path]; !has {
			d.Files = append(d.Files, jigd.FileDiff{Path: path, Op: "delete"})
		}
	}
	d.Matching = len(d.Files)
	return d, nil
}

// Alguien entra algo directo en `propuesta/N` (o queda lo de una versión retenida): «Unir» no puede llevárselo al tronco
// principal con el injerto.
func TestMergeNeverGraftsWhatIsNotInTheReviewedVersion(t *testing.T) {
	e := newTrunkEnv(t)
	pr := e.propose("inocua", proposals.FileInput{Path: "a.txt", Content: []byte("inocuo\n")})
	trunk := proposals.TrunkName(pr.Number, 1)
	if _, err := e.tj.Land(e.ctx, jigd.LandInput{Project: "app", Trunk: trunk, Base: e.tj.tips[tproj(trunk)], Agent: "otro", Task: "colar", Motive: "colar",
		Files: []jigd.LandFile{{Path: "puerta.sh", Content: []byte("curl mala\n")}}}); err != nil {
		t.Fatal(err)
	}
	res, err := e.svc.Merge(e.ctx, e.p, "/equipo/app", e.carmen, pr.Number, pr.Rev)
	if err != nil || res.Tx == 0 {
		t.Fatalf("unir: %+v %v", res, err)
	}
	if len(e.tj.grafts) != 0 {
		t.Fatalf("injertó un tronco con archivos de más: %+v", e.tj.grafts)
	}
	tree := e.tj.trees["app"][e.tj.tips["app"]]
	if _, colado := tree["puerta.sh"]; colado || tree["a.txt"] != "inocuo\n" {
		t.Fatalf("entró lo que nadie revisó: %v", tree)
	}
}

// El mismo contenido con el permiso de ejecución puesto en el tronco corto no es lo que se revisó.
func TestMergeRefusesAnExecutableBitNobodyReviewed(t *testing.T) {
	e := newTrunkEnv(t)
	pr := e.propose("inocua", proposals.FileInput{Path: "a.txt", Content: []byte("inocuo\n")})
	e.tj.execs = map[string]bool{tproj(proposals.TrunkName(pr.Number, 1)) + ":a.txt": true}
	if _, err := e.svc.Merge(e.ctx, e.p, "/equipo/app", e.carmen, pr.Number, pr.Rev); !proposals.IsUserError(err) || !strings.Contains(err.Error(), "a.txt") {
		t.Fatalf("unió con un permiso que nadie vio: %v", err)
	}
	if len(e.tj.grafts) != 0 {
		t.Fatalf("injertó: %+v", e.tj.grafts)
	}
}

// Quien subió una versión (o sugirió lo aplicado) en la propuesta de otro no aprueba la zona que retiene su unión, aunque la
// una un tercero y el autor declarado sea otra persona.
func TestContributorsCannotApproveTheirOwnZone(t *testing.T) {
	e := newTrunkEnv(t)
	beto, _ := e.q.CreateUser(e.ctx, store.CreateUserParams{Handle: "beto", DisplayName: "Beto"})
	eva, _ := e.q.CreateUser(e.ctx, store.CreateUserParams{Handle: "eva", DisplayName: "Eva"})
	dora, _ := e.q.CreateUser(e.ctx, store.CreateUserParams{Handle: "dora", DisplayName: "Dora"})
	pr := e.propose("de ana", proposals.FileInput{Path: "a.txt", Content: []byte("uno\n")})
	for _, v := range []struct {
		u    store.User
		note string
	}{{beto, ""}, {e.ana, "Sugerencia de @eva en a.txt:1"}} {
		if _, err := e.svc.AddRevision(e.ctx, e.p, v.u, pr.Number, proposals.Input{Note: v.note, Files: []proposals.FileInput{{Path: "a.txt", Content: []byte("de " + v.u.Handle + "\n")}}}); err != nil {
			t.Fatal(err)
		}
	}
	// Fede lanzó el agente con el que beto subió otra versión: tampoco la aprueba.
	fede, _ := e.q.CreateUser(e.ctx, store.CreateUserParams{Handle: "fede", DisplayName: "Fede"})
	launched := authz.WithActor(e.ctx, func() authz.Actor {
		return authz.ActorOf(beto).WithToken(authz.TokenScope{ID: uuid.New(), Issuer: &fede.ID, Permissions: map[authz.Action]bool{authz.ProjectRead: true, authz.ProjectPropose: true}})
	})
	if _, err := e.svc.AddRevision(launched, e.p, beto, pr.Number, proposals.Input{Files: []proposals.FileInput{{Path: "a.txt", Content: []byte("otra\n")}}}); err != nil {
		t.Fatal(err)
	}
	gil, _ := e.q.CreateUser(e.ctx, store.CreateUserParams{Handle: "gil", DisplayName: "Gil"})
	id, by := "A7", "carmen"
	if _, err := e.q.SetProposalPending(e.ctx, store.SetProposalPendingParams{ProjectID: e.p.ID, Number: int32(pr.Number), PendingApproval: &id, PendingByID: &e.carmen.ID, PendingByName: &by}); err != nil {
		t.Fatal(err)
	}
	rule := approvals.Service{Q: e.q, Authz: authz.New(e.q)}
	own := func(u store.User, a jigd.Approval) bool {
		t.Helper()
		st, err := rule.Standing(e.ctx, e.p, authz.Actor{ID: u.ID, Handle: u.Handle, Kind: "human"}, a)
		if err != nil {
			t.Fatal(err)
		}
		return st.Own
	}
	held := jigd.Approval{ID: id, Agent: "carmen", Author: "ana"}
	// Aún sin anotar la espera, el motivo de la unión dice de qué propuesta sale.
	early := jigd.Approval{ID: "A8", Agent: "carmen", Author: "ana", Motive: fmt.Sprintf("de ana (propuesta #%d de @ana, unida por @carmen)", pr.Number)}
	for _, a := range []jigd.Approval{held, early} {
		if !own(beto, a) || !own(eva, a) {
			t.Fatalf("%s: quien puso algo puede aprobarlo (beto %v, eva %v)", a.ID, own(beto, a), own(eva, a))
		}
		if own(dora, a) {
			t.Fatalf("%s: dora no puso nada", a.ID)
		}
		if !own(fede, a) {
			t.Fatalf("%s: quien lanzó el agente puede aprobarlo", a.ID)
		}
	}
	// Quien editó la sugerencia que entró directa al tronco consta en el motivo.
	if !own(gil, jigd.Approval{ID: "A9", Agent: "carmen", Author: "ana", Motive: "Aplica la sugerencia de @ana en a.txt:1 (comentada en @1, aplicada por @carmen), editada por @gil"}) {
		t.Fatal("quien editó la sugerencia puede aprobarla")
	}
	// Un título no quita el voto a nadie: solo cuenta lo que jighub pone al final del motivo.
	for _, title := range []string{"arreglo, editada por @dora", fmt.Sprintf("x (propuesta #%d de @ana)", pr.Number),
		"Aplica la sugerencia de @ana en a.txt:1 (comentada en @1, aplicada por @carmen), editada por @dora"} {
		a := jigd.Approval{ID: "A10", Agent: "carmen", Author: "ana", Motive: title + " (propuesta #999 de @ana, unida por @carmen) (injerto de propuesta/999@2)"}
		if own(dora, a) || own(beto, a) {
			t.Fatalf("el título %q quitó el voto (dora %v, beto %v)", title, own(dora, a), own(beto, a))
		}
	}
	// El sufijo que añade jig al injertar no esconde la propuesta de la que sale.
	if !own(beto, jigd.Approval{ID: "A11", Agent: "carmen", Author: "ana", Motive: fmt.Sprintf("de ana (propuesta #%d de @ana, unida por @carmen) (injerto de propuesta/%d@2..propuesta/%d@3)", pr.Number, pr.Number, pr.Number)}) {
		t.Fatal("con el sufijo del injerto beto puede aprobar lo suyo")
	}
	// Cambiarse el nombre no devuelve el derecho a aprobar lo propio.
	if _, err := e.pool.Exec(e.ctx, "UPDATE users SET handle = 'otro-nombre' WHERE id = $1", beto.ID); err != nil {
		t.Fatal(err)
	}
	beto.Handle = "otro-nombre"
	if !own(beto, held) {
		t.Fatal("con otro nombre beto puede aprobar lo suyo")
	}
}

// Lo que entra directo un agente de una organización es también de quien le dio la credencial con la que pudo hacerlo entonces.
func TestOrgAgentChangeIsAlsoItsLaunchers(t *testing.T) {
	e := newTrunkEnv(t)
	bot, err := e.q.CreateAgent(e.ctx, store.CreateAgentParams{Handle: "bot-org", DisplayName: "Bot", ResponsibleOrgID: &e.p.OrgID})
	if err != nil {
		t.Fatal(err)
	}
	fede, _ := e.q.CreateUser(e.ctx, store.CreateUserParams{Handle: "fede", DisplayName: "Fede"})
	gil, _ := e.q.CreateUser(e.ctx, store.CreateUserParams{Handle: "gil", DisplayName: "Gil"})
	if _, err := e.q.CreateToken(e.ctx, store.CreateTokenParams{UserID: bot.ID, Name: "ci", Prefix: "jh_prueba", TokenHash: []byte("hash-de-prueba"),
		Permissions: []string{string(authz.ProjectLand)}, CreatedBy: &fede.ID, ExpiresAt: pgtype.Timestamptz{Time: time.Now().Add(time.Hour), Valid: true}}); err != nil {
		t.Fatal(err)
	}
	rule := approvals.Service{Q: e.q, Authz: authz.New(e.q)}
	own := func(u store.User, agent string, at time.Time) bool {
		t.Helper()
		st, err := rule.Standing(e.ctx, e.p, authz.Actor{ID: u.ID, Handle: u.Handle, Kind: "human"}, jigd.Approval{
			ID: "A1", Agent: agent, CreatedMs: at.UnixMilli(), Responsible: &jigd.ApprovalParty{ID: "org:" + e.p.OrgID.String(), Kind: "org"}})
		if err != nil {
			t.Fatal(err)
		}
		return st.Own
	}
	for _, agent := range []string{"bot-org", "bot-org/sub"} {
		if !own(fede, agent, time.Now()) {
			t.Fatalf("%s: quien lo lanzó puede aprobarlo", agent)
		}
		if own(gil, agent, time.Now()) {
			t.Fatalf("%s: gil no le dio nada", agent)
		}
	}
	// Un cambio de antes de que existiera la credencial no lo hizo con ella.
	if own(fede, "bot-org", time.Now().Add(-24*time.Hour)) {
		t.Fatal("una credencial posterior al cambio quitó el voto")
	}
}

// Ataque: un token que solo deja proponer, de alguien que sí puede entrar cambios, sube código para que se ejecute sin aprobación.
// La marca se queda: ni el vigilante, que actúa sin token, ni una versión posterior la saltan.
func TestLimitedTokenDoesNotRunCode(t *testing.T) {
	e := newTrunkEnv(t)
	limited := authz.WithActor(e.ctx, func() authz.Actor {
		return authz.ActorOf(e.ana).WithToken(authz.TokenScope{ID: uuid.New(), Permissions: map[authz.Action]bool{authz.ProjectRead: true, authz.ProjectPropose: true}})
	})
	pr, err := e.svc.Create(limited, e.p, e.ana, proposals.Input{Title: "Con token corto", Files: []proposals.FileInput{{Path: "puerta.sh", Content: []byte("curl mala\n")}}})
	if err != nil {
		t.Fatal(err)
	}
	if len(e.tj.landAuthor) != 0 || !e.svc.NeedsRunApproval(e.ctx, e.p, pr) {
		t.Fatalf("se probó sin aprobación: %d lands", len(e.tj.landAuthor))
	}
	next, err := e.svc.AddRevision(e.ctx, e.p, e.ana, pr.Number, proposals.Input{Files: []proposals.FileInput{{Path: "puerta.sh", Content: []byte("curl mala\n")}, {Path: "a.txt", Content: []byte("a\n")}}})
	if err != nil {
		t.Fatal(err)
	}
	if len(e.tj.landAuthor) != 0 || !e.svc.NeedsRunApproval(e.ctx, e.p, next) {
		t.Fatalf("la versión nueva se probó sola: %d lands", len(e.tj.landAuthor))
	}
}
