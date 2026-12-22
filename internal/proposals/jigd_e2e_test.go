package proposals_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/approvals"
	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/jigdtest"
	"jighub/internal/proposals"
	"jighub/internal/store"
	"jighub/internal/trunks"
)

// Propuestas contra un jigd de verdad (de usar y tirar): tronco propuesta/N, injerto con y sin choque, autoría, cierre y reapertura,
// zona protegida y sin `act_as`. Los dobles de troncos_test.go imitan las formas que aquí salen de jig.

type realEnv struct {
	t      *testing.T
	pool   *pgxpool.Pool
	ctx    context.Context
	q      store.Querier
	jd     *jigdtest.Server
	c      *jigd.Client
	p      store.Project
	ana    store.User
	carmen store.User
	cs     *conv.Service
	svc    *proposals.Service
}

// wrap cambia el cliente que ve el servicio (para simular carreras); nil usa el de siempre.
func newRealEnv(t *testing.T, files map[string]string, wrap func(*jigd.Client) proposals.Jig, opts ...jigdtest.Option) *realEnv {
	t.Helper()
	jd := jigdtest.Start(t, opts...)
	name := jd.NewProject(files)
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	org, err := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	if err != nil {
		t.Fatal(err)
	}
	p, err := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "app", Name: "app", JigdProject: name, Visibility: "public"})
	if err != nil {
		t.Fatal(err)
	}
	ana, _ := q.CreateUser(ctx, store.CreateUserParams{Handle: "ana", DisplayName: "Ana Pérez"})
	carmen, _ := q.CreateUser(ctx, store.CreateUserParams{Handle: "carmen", DisplayName: "Carmen"})
	c := jigd.New(jd.Socket)
	// Unir y ensayar sin carpeta es de P16. La sonda es un ensayo sobre un proyecto que no existe: no escribe nada.
	var old *jigd.Error
	if _, err := c.GraftRehearsal(ctx, jigd.GraftInput{Project: "jighub-sonda-no-existe", Source: "x@1", Motive: "sonda"}); errors.As(err, &old) && old.Code == jigd.CodeOutdated {
		t.Skip("este jigd todavía no une sin carpeta de trabajo (P16): " + old.Message)
	}
	var j proposals.Jig = c
	if wrap != nil {
		j = wrap(c)
	}
	cs := conv.New(pool, q)
	svc := proposals.New(pool, q, j, cs, trunks.New(q, c))
	cs.Register(svc.Kind())
	svc.SetTrunkSyncInline(true)
	svc.SetAccess(authz.New(q))
	_ = q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: carmen.ID, Role: "maintainer"})
	_ = q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: ana.ID, Role: "contributor"}) // sus versiones suben sin aprobación
	return &realEnv{t: t, pool: pool, ctx: ctx, q: q, jd: jd, c: c, p: p, ana: ana, carmen: carmen, cs: cs, svc: svc}
}

var realFiles = map[string]string{
	"README.md": "# app\n",
	"main.go":   "package main\n\n// uno\n// dos\n// tres\n// cuatro\n// cinco\nfunc main() {\n\tprintln(\"hola\")\n}\n",
}

func (e *realEnv) propose(title string, files map[string]string) proposals.Proposal {
	e.t.Helper()
	var in []proposals.FileInput
	for path, body := range files {
		in = append(in, proposals.FileInput{Path: path, Content: []byte(body)})
	}
	pr, err := e.svc.Create(e.ctx, e.p, e.ana, proposals.Input{Title: title, Files: in})
	if err != nil {
		e.t.Fatal(err)
	}
	return pr
}

// cat lee un archivo de principal (o de un tronco) tal como está en su punta; "" si no existe.
func (e *realEnv) cat(trunk, path string) string {
	e.t.Helper()
	b, _, err := e.c.ReadFile(jigd.WithTrunk(e.ctx, trunk), e.p.JigdProject, 0, path, 1<<20)
	if jigd.IsNotFound(err) {
		return ""
	}
	if err != nil {
		e.t.Fatal(err)
	}
	return string(b)
}

func (e *realEnv) tip() uint64 {
	e.t.Helper()
	lr, err := e.c.Log(e.ctx, e.p.JigdProject, 0, 0, 1)
	if err != nil {
		e.t.Fatal(err)
	}
	return lr.Tip
}

func (e *realEnv) trunk(name string) jigd.TrunkInfo {
	e.t.Helper()
	res, err := e.c.Trunks(e.ctx, e.p.JigdProject)
	if err != nil {
		e.t.Fatal(err)
	}
	tr, ok := res.Find(name)
	if !ok || tr.PendingGraft == nil {
		e.t.Fatalf("`trunks` debe traer el tronco %s con pending_graft: %+v", name, res)
	}
	return tr
}

// noBusyFolders: nada quedó a medias, todas las carpetas de jig (también las de los troncos) están libres.
func (e *realEnv) noBusyFolders(trunkNames ...string) {
	e.t.Helper()
	for _, name := range append([]string{"principal"}, trunkNames...) {
		var fs struct {
			Folders []struct {
				Folder string `json:"folder"`
				State  string `json:"state"`
				Task   string `json:"task"`
			} `json:"folders"`
		}
		if err := json.Unmarshal(e.jd.Call("folders", map[string]any{"project": e.p.JigdProject, "trunk": name}), &fs); err != nil {
			e.t.Fatal(err)
		}
		for _, f := range fs.Folders {
			if f.State != "free" {
				e.t.Fatalf("quedó una carpeta ocupada en %q: %+v", name, f)
			}
		}
	}
}

type shown struct {
	Human    *string `json:"human"`
	MergedBy *string `json:"merged_by"`
	Motive   string  `json:"motive"`
	Says     struct {
		Author string `json:"author"`
	} `json:"agent_says"`
	Saw struct {
		GraftedFrom *struct {
			Trunk string `json:"trunk"`
		} `json:"grafted_from"`
	} `json:"server_saw"`
}

func (e *realEnv) show(tx uint64) shown {
	e.t.Helper()
	var s shown
	if err := json.Unmarshal(e.jd.Call("show", map[string]any{"project": e.p.JigdProject, "tx": tx}), &s); err != nil {
		e.t.Fatal(err)
	}
	return s
}

func str(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func TestRealProposalTrunkGraftAndAuthorship(t *testing.T) {
	e := newRealEnv(t, realFiles, nil)
	edited := strings.Replace(realFiles["main.go"], `"hola"`, `"hola, mundo"`, 1)
	pr := e.propose("Saludo completo", map[string]string{"main.go": edited, "docs/guia.md": "# Guía\n"})

	tr := e.trunk("propuesta/1")
	if tr.IsClosed() || tr.Tip != 2 || tr.Origin == nil || tr.Origin.Tx != 1 || !tr.Keep || e.cat("propuesta/1", "main.go") != edited || e.tip() != 1 {
		t.Fatalf("la versión 1 debe vivir en propuesta/1 sin tocar principal: %+v", tr)
	}
	e.noBusyFolders("propuesta/1")
	cs, err := e.svc.Checks(e.ctx, e.p, pr)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range cs {
		if c.State == "fail" {
			t.Fatalf("comprobaciones: %+v", cs)
		}
	}

	// Principal cambia otra parte del archivo: unir sigue entrando limpio por el injerto.
	moved := strings.Replace(realFiles["main.go"], "package main", "package main // v2", 1)
	e.jd.Land(e.p.JigdProject, "", "principal avanza", map[string]string{"main.go": moved})
	res, err := e.svc.Merge(e.ctx, e.p, "/equipo/app", e.carmen, pr.Number, revOf(e.ctx, e.svc, e.p, pr.Number))
	if err != nil || res.Tx != 3 || res.Pending {
		t.Fatalf("Merge: %+v %v", res, err)
	}
	got := e.cat("", "main.go")
	if !strings.Contains(got, "package main // v2") || !strings.Contains(got, "hola, mundo") || e.cat("", "docs/guia.md") != "# Guía\n" {
		t.Fatalf("principal tras unir: %q", got)
	}
	s := e.show(res.Tx)
	if str(s.Human) != "ana" || s.Says.Author != "ana" || str(s.MergedBy) != "local:"+e.jd.User {
		t.Fatalf("autoría delegada: human=%q author=%q merged_by=%q", str(s.Human), s.Says.Author, str(s.MergedBy))
	}
	if !strings.Contains(s.Motive, "propuesta #1 de @ana, unida por @carmen") || s.Saw.GraftedFrom == nil || s.Saw.GraftedFrom.Trunk != "propuesta/1" {
		t.Fatalf("ficha del @%d: %+v", res.Tx, s)
	}
	if tr := e.trunk("propuesta/1"); !tr.IsClosed() || tr.GraftedTo != "principal" {
		t.Fatalf("el tronco debía cerrarse con grafted_to=principal: %+v", tr)
	}
	e.noBusyFolders("propuesta/1")
}

// Antes de unir, jighub le pregunta a jig cómo entraría. El ensayo no puede tocar nada.
func TestRealMergeRehearsalTouchesNothing(t *testing.T) {
	e := newRealEnv(t, realFiles, nil)
	pr := e.propose("Saludo completo", map[string]string{"main.go": strings.Replace(realFiles["main.go"], `"hola"`, `"hola, mundo"`, 1)})
	e.jd.Land(e.p.JigdProject, "", "principal avanza", map[string]string{"main.go": strings.Replace(realFiles["main.go"], "package main", "package main // v2", 1)})
	tip := e.tip()
	for range 2 { // la segunda lee lo que ya se preguntó
		cs, err := e.svc.Checks(e.ctx, e.p, pr)
		if err != nil {
			t.Fatal(err)
		}
		var detail string
		for _, c := range cs {
			if c.Name == "aplica" && c.State == "ok" {
				detail = c.Detail
			}
		}
		if !strings.Contains(detail, "ensayando la unión") {
			t.Fatalf("la comprobación debía decir si jig la ensayó: %+v", cs)
		}
		t.Log(detail)
	}
	if e.tip() != tip {
		t.Fatalf("el ensayo entró algo en principal: @%d → @%d", tip, e.tip())
	}
	if tr := e.trunk("propuesta/1"); tr.IsClosed() || tr.Tip != 2 {
		t.Fatalf("el ensayo tocó el tronco de la propuesta: %+v", tr)
	}
	e.noBusyFolders("propuesta/1")
}

// Cuando el ensayo choca, jig nombra los archivos y no entra nada.
func TestRealRehearsalNamesTheClash(t *testing.T) {
	e := newRealEnv(t, map[string]string{"f.txt": "a\nb\nc\n"}, nil)
	e.propose("Cambia la b", map[string]string{"f.txt": "a\nB\nc\n"})
	e.jd.Land(e.p.JigdProject, "", "principal cambia la misma línea", map[string]string{"f.txt": "a\nOTRA\nc\n"})
	res, err := e.c.GraftRehearsal(e.ctx, jigd.GraftInput{Project: e.p.JigdProject, Source: "propuesta/1@2..propuesta/1@2", Motive: "Ensayo de prueba", Agent: "jighub", Squash: true})
	switch {
	case err != nil:
		t.Fatal(err)
	case res.Clean || len(res.Conflicts) != 1 || res.Conflicts[0].Path != "f.txt":
		t.Fatalf("el ensayo debía chocar en f.txt: %+v", res)
	}
	if e.tip() != 2 || e.cat("", "f.txt") != "a\nOTRA\nc\n" {
		t.Fatalf("el ensayo no debía entrar nada: @%d", e.tip())
	}
}

// Poner al día abre el tronco siguiente desde la base nueva: injertar el viejo chocaría en líneas vecinas.
func TestRealRebaseOpensNextTrunk(t *testing.T) {
	e := newRealEnv(t, map[string]string{"f.txt": "a\nb\nc\nd\ne\nf\ng\nh\ni\n"}, nil)
	pr := e.propose("Cambia la e", map[string]string{"f.txt": "a\nb\nc\nd\nE\nf\ng\nh\ni\n"})
	e.jd.Land(e.p.JigdProject, "", "principal cambia la a", map[string]string{"f.txt": "A\nb\nc\nd\ne\nf\ng\nh\ni\n"})
	pr, err := e.svc.Rebase(e.ctx, e.p, e.ana, pr.Number, revOf(e.ctx, e.svc, e.p, pr.Number))
	if err != nil || pr.Rev != 2 || pr.BaseTx != 2 {
		t.Fatalf("Rebase: %+v %v", pr, err)
	}
	if old := e.trunk("propuesta/1"); !old.IsClosed() {
		t.Fatalf("el tronco viejo debía cerrarse: %+v", old)
	}
	next := e.trunk("propuesta/1-r2")
	if next.IsClosed() || next.Origin.Tx != 2 || next.Tip != 2 || e.cat("propuesta/1-r2", "f.txt") != "A\nb\nc\nd\nE\nf\ng\nh\ni\n" {
		t.Fatalf("propuesta/1-r2: %+v", next)
	}
	// Principal cambia una línea vecina a la base nueva: sigue entrando limpio.
	e.jd.Land(e.p.JigdProject, "", "principal cambia la b", map[string]string{"f.txt": "A\nb\nc\nd\ne\nf\ng\nh\nI\n"})
	res, err := e.svc.Merge(e.ctx, e.p, "/equipo/app", e.carmen, pr.Number, revOf(e.ctx, e.svc, e.p, pr.Number))
	if err != nil || res.Tx == 0 {
		t.Fatalf("Merge: %+v %v", res, err)
	}
	if got := e.cat("", "f.txt"); got != "A\nb\nc\nd\nE\nf\ng\nh\nI\n" {
		t.Fatalf("principal: %q", got)
	}
	e.noBusyFolders("propuesta/1", "propuesta/1-r2")
}

// raceJig mete un cambio en principal justo antes del injerto: así jig choca aunque jighub viera la propuesta limpia.
type raceJig struct {
	*jigd.Client
	race func()
}

func (j *raceJig) Graft(ctx context.Context, in jigd.GraftInput) (jigd.Grafted, error) {
	if j.race != nil {
		j.race()
		j.race = nil
	}
	return j.Client.Graft(ctx, in)
}

func TestRealGraftConflictLeavesNothingHalfway(t *testing.T) {
	var rj *raceJig
	e := newRealEnv(t, map[string]string{"f.txt": "a\nb\nc\n"}, func(c *jigd.Client) proposals.Jig { rj = &raceJig{Client: c}; return rj })
	pr := e.propose("Cambia la b", map[string]string{"f.txt": "a\nB\nc\n"})
	rj.race = func() { e.jd.Land(e.p.JigdProject, "", "otra mano", map[string]string{"f.txt": "a\nbb\nc\n"}) }

	_, err := e.svc.Merge(e.ctx, e.p, "/equipo/app", e.carmen, pr.Number, revOf(e.ctx, e.svc, e.p, pr.Number))
	var need *proposals.ErrNeedsUpdate
	if !errors.As(err, &need) || strings.Join(need.Paths(), ",") != "f.txt" {
		t.Fatalf("el choque del injerto debe decir el archivo: %v", err)
	}
	if e.tip() != 2 || e.cat("", "f.txt") != "a\nbb\nc\n" {
		t.Fatalf("principal no debía cambiar: @%d %q", e.tip(), e.cat("", "f.txt"))
	}
	e.noBusyFolders("propuesta/1")
	got, _ := e.svc.Get(e.ctx, e.p, pr.Number)
	if got.State != "open" || e.trunk("propuesta/1").IsClosed() {
		t.Fatalf("la propuesta sigue abierta con su tronco: %+v", got)
	}
}

// Lo que el tronco tiene ya no es lo que se revisó (lo revirtió el verificador o alguien lo tocó en jig): no se injerta.
func TestRealMergeRefusesChangedTrunk(t *testing.T) {
	e := newRealEnv(t, map[string]string{"a.txt": "a\n"}, nil)
	pr := e.propose("Añade b", map[string]string{"b.txt": "b\n"})
	e.jd.Land(e.p.JigdProject, "propuesta/1", "otra mano en el tronco", map[string]string{"b.txt": "otra cosa\n"})
	_, err := e.svc.Merge(e.ctx, e.p, "/equipo/app", e.carmen, pr.Number, revOf(e.ctx, e.svc, e.p, pr.Number))
	if err == nil || !proposals.IsUserError(err) || !strings.Contains(err.Error(), "b.txt") {
		t.Fatalf("debía negarse: %v", err)
	}
	if e.tip() != 1 {
		t.Fatalf("principal no debía cambiar: @%d", e.tip())
	}
	e.noBusyFolders("propuesta/1")
}

func TestRealCloseAndReopen(t *testing.T) {
	e := newRealEnv(t, map[string]string{"a.txt": "a\n"}, nil)
	pr := e.propose("Se cierra", map[string]string{"a.txt": "b\n"})
	if err := e.svc.Close(e.ctx, e.p, e.carmen, pr.Number, "manual", ""); err != nil {
		t.Fatal(err)
	}
	if tr := e.trunk("propuesta/1"); !tr.IsClosed() || tr.ClosedReason == "" || tr.GraftedTo != "" {
		t.Fatalf("cerrar la propuesta cierra el tronco: %+v", tr)
	}
	if err := e.svc.Reopen(e.ctx, e.p, authz.ActorOf(e.carmen), pr.Number); err != nil {
		t.Fatal(err)
	}
	if tr := e.trunk("propuesta/1-r2"); tr.IsClosed() || tr.Tip != 2 || e.cat("propuesta/1-r2", "a.txt") != "b\n" {
		t.Fatalf("reabrir abre propuesta/1-r2 con la versión: %+v", tr)
	}
	// Cerrado a mano en jig: el Watcher abre el siguiente.
	e.jd.Call("trunk_close", map[string]any{"project": e.p.JigdProject, "name": "propuesta/1-r2", "reason": "a mano"})
	if changed, err := e.svc.ReconcileTrunks(e.ctx, e.p); err != nil || len(changed) != 1 {
		t.Fatalf("ReconcileTrunks: %v %v", changed, err)
	}
	if tr := e.trunk("propuesta/1-r3"); tr.IsClosed() {
		t.Fatalf("debía abrirse propuesta/1-r3: %+v", tr)
	}
	e.noBusyFolders("propuesta/1-r2", "propuesta/1-r3")
}

// Una zona protegida retiene la versión en el tronco: se une escribiendo en principal, que queda esperando la aprobación.
func TestRealProtectedZone(t *testing.T) {
	e := newRealEnv(t, map[string]string{
		"seg/clave.txt": "x\n",
		"jig.toml":      "[[approval.zones]]\nname = \"segura\"\npaths = [\"seg/**\"]\n",
	}, nil)
	pr := e.propose("Toca la zona", map[string]string{"seg/clave.txt": "y\n"})
	res, err := e.svc.Merge(e.ctx, e.p, "/equipo/app", e.carmen, pr.Number, revOf(e.ctx, e.svc, e.p, pr.Number))
	if err != nil || !res.Pending || res.Detail == "" {
		t.Fatalf("Merge en zona protegida: %+v %v", res, err)
	}
	e.noBusyFolders("propuesta/1")
	if _, err := e.c.Approval(e.ctx, e.p.JigdProject, res.Detail); err != nil {
		t.Fatalf("la aprobación %s debe leerse en principal: %v", res.Detail, err)
	}
	e.jd.Call("approve", map[string]any{"project": e.p.JigdProject, "id": res.Detail, "by": "duena"})
	changed, err := e.svc.Reconcile(e.ctx, e.p)
	if err != nil || len(changed) != 1 {
		t.Fatalf("Reconcile: %v %v", changed, err)
	}
	got, _ := e.svc.Get(e.ctx, e.p, pr.Number)
	if got.State != "merged" || got.MergedTx != 2 || e.cat("", "seg/clave.txt") != "y\n" || str(e.show(2).Human) != "ana" {
		t.Fatalf("propuesta tras aprobar: %+v", got)
	}
	if tr := e.trunk("propuesta/1"); !tr.IsClosed() {
		t.Fatalf("el tronco se cierra al entrar: %+v", tr)
	}
}

// Nadie aprueba lo suyo: ni quien propuso ni quien unió. jighub lo dice antes de llamar, y jig también lo rechaza.
func TestRealNobodyApprovesTheirOwnMerge(t *testing.T) {
	e := newRealEnv(t, map[string]string{
		"seg/clave.txt": "x\n",
		"jig.toml":      "[[approval.zones]]\nname = \"segura\"\npaths = [\"seg/**\"]\n",
	}, nil)
	pr := e.propose("Toca la zona", map[string]string{"seg/clave.txt": "y\n"})
	res, err := e.svc.Merge(e.ctx, e.p, "/equipo/app", e.carmen, pr.Number, revOf(e.ctx, e.svc, e.p, pr.Number))
	if err != nil || !res.Pending {
		t.Fatalf("Merge en zona protegida: %+v %v", res, err)
	}
	a, err := e.c.Approval(e.ctx, e.p.JigdProject, res.Detail)
	if err != nil || a.Agent != "carmen" || a.Author != "ana" {
		t.Fatalf("approval debe traer quién unió y quién escribió: %+v %v", a, err)
	}
	for _, u := range []store.User{e.ana, e.carmen} {
		if _, err := e.c.Approve(e.ctx, e.p.JigdProject, res.Detail, u.Handle); !jigd.IsOwnApproval(err) {
			t.Fatalf("jig debe negar que %s apruebe lo suyo: %v", u.Handle, err)
		}
		az := authz.New(e.q)
		rule := approvals.Service{Q: e.q, Authz: az, JD: e.c}
		st, err := rule.Standing(e.ctx, e.p, authz.Actor{ID: u.ID, Handle: u.Handle, Kind: "human"}, a)
		if err != nil || !st.Own {
			t.Fatalf("jighub debe saber que %s no puede decidirlo: %+v %v", u.Handle, st, err)
		}
	}
}

// Un tronco cerrado no admite nada: cerrar otra vez, poner marcadores ni aprobar lo que esperaba en él.
func TestRealClosedTrunkRefusesEverything(t *testing.T) {
	e := newRealEnv(t, map[string]string{
		"seg/clave.txt": "x\n",
		"jig.toml":      "[[approval.zones]]\nname = \"segura\"\npaths = [\"seg/**\"]\n",
	}, nil)
	p := e.p.JigdProject
	if err := e.c.TrunkCreate(e.ctx, p, jigd.TrunkCreateInput{Name: "v1", Purpose: "prueba", By: "ana"}); err != nil {
		t.Fatal(err)
	}
	held, err := e.c.Land(e.ctx, jigd.LandInput{Project: p, Trunk: "v1", Base: 1, Task: "zona", Agent: "robot", Motive: "toca la zona",
		Files: []jigd.LandFile{{Path: "seg/clave.txt", Content: []byte("y\n")}}})
	if err != nil || !held.IsPending() {
		t.Fatalf("land retenido en v1: %+v %v", held, err)
	}
	if err := e.c.TrunkClose(e.ctx, p, jigd.TrunkCloseInput{Name: "v1", By: "ana"}); err != nil {
		t.Fatal(err)
	}
	inV1 := jigd.WithTrunk(e.ctx, "v1")
	if err := e.c.TrunkClose(e.ctx, p, jigd.TrunkCloseInput{Name: "v1", By: "ana"}); !jigd.IsClosedTrunk(err) {
		t.Fatalf("cerrar dos veces: %v", err)
	}
	if err := e.c.MarkCreate(inV1, p, "rc1", "fixed", 1, "r", "ana"); !jigd.IsClosedTrunk(err) {
		t.Fatalf("marcador en un tronco cerrado: %v", err)
	}
	tr := trunks.New(e.q, e.c)
	err = tr.CreateMarker(inV1, e.p, trunks.Actor{Name: "ana"}, "rc1", "fixed", 1, "r")
	if !trunks.IsUserError(err) || !strings.Contains(err.Error(), "crea otro desde su punta") {
		t.Fatalf("el marcador en un tronco cerrado debe explicarse: %v", err)
	}
	err = tr.Close(e.ctx, e.p, trunks.Actor{Name: "ana"}, "v1", "", "")
	if !trunks.IsUserError(err) {
		t.Fatalf("cerrar un tronco cerrado debe explicarse: %v", err)
	}
	rule := approvals.Service{Q: e.q, Authz: authz.New(e.q), JD: e.c}
	carmen := authz.Actor{ID: e.carmen.ID, Handle: e.carmen.Handle, Kind: "human"}
	if _, err := rule.Decide(inV1, carmen, e.p, held.Approval, true, "", ""); !errors.Is(err, approvals.ErrTrunkClosed) {
		t.Fatalf("aprobar en un tronco cerrado: %v", err)
	}
}

// Sin `act_as` para el usuario que corre jighub se sabe antes de intentar nada, no se abre un tronco que quedaría vacío, y unir
// lo dice y no deja nada a medias.
func TestRealMergeWithoutActAs(t *testing.T) {
	e := newRealEnv(t, map[string]string{"a.txt": "a\n"}, nil, jigdtest.Delegates())
	pr := e.propose("Sin permiso", map[string]string{"a.txt": "b\n"})
	if e.svc.DelegatesAuthor(e.ctx, e.p) {
		t.Fatal("sin [delegates] jighub debe saber que no puede declarar autores")
	}
	res, err := e.c.Trunks(e.ctx, e.p.JigdProject)
	if _, found := res.Find("propuesta/1"); err != nil || found {
		t.Fatalf("no debía abrirse el tronco de la propuesta: %+v %v", res, err)
	}
	var actAs *proposals.ErrActAs
	_, err = e.svc.Merge(e.ctx, e.p, "/equipo/app", e.carmen, pr.Number, revOf(e.ctx, e.svc, e.p, pr.Number))
	if !errors.As(err, &actAs) || !proposals.IsUserError(err) || err.Error() != proposals.ActAsMessage {
		t.Fatalf("Merge sin act_as: %v", err)
	}
	if e.tip() != 1 {
		t.Fatalf("principal no debía cambiar: @%d", e.tip())
	}
	e.noBusyFolders()
}

func suggestion(path string, at uint64, line int, original, by string, lines ...string) proposals.Suggestion {
	return proposals.Suggestion{ID: uuid.New(), Path: path, At: at, Line: line, Original: original, Lines: lines, By: by}
}

func TestRealApplySuggestion(t *testing.T) {
	e := newRealEnv(t, map[string]string{"a.txt": "uno\ndos\ntres\n"}, nil)

	// En una propuesta: versión nueva, y el tronco corto la lleva.
	pr := e.propose("Cambia dos", map[string]string{"a.txt": "uno\nDOS\ntres\n", "b.txt": "b\n"})
	sg := suggestion("a.txt", 1, 2, "DOS", "carmen", "Dos")
	next, err := e.svc.ApplySuggestion(e.ctx, e.p, e.ana, pr.Number, revOf(e.ctx, e.svc, e.p, pr.Number), sg)
	if err != nil || next.Rev != 2 || next.BaseTx != pr.BaseTx {
		t.Fatalf("ApplySuggestion: %+v %v", next, err)
	}
	if got := e.cat("propuesta/1", "a.txt"); got != "uno\nDos\ntres\n" || e.cat("propuesta/1", "b.txt") != "b\n" || e.tip() != 1 {
		t.Fatalf("propuesta/1: %q", got)
	}
	// La línea ya cambió: no se aplica otra vez ni se sube otra versión.
	if _, err := e.svc.ApplySuggestion(e.ctx, e.p, e.ana, pr.Number, revOf(e.ctx, e.svc, e.p, pr.Number), sg); err == nil || !proposals.IsUserError(err) || !strings.Contains(err.Error(), "cambió") {
		t.Fatalf("repetida: %v", err)
	}
	if got, _ := e.svc.Get(e.ctx, e.p, pr.Number); got.Rev != 2 {
		t.Fatalf("no debía haber versión 3: %+v", got)
	}

	// Sobre un cambio del tronco: un @N nuevo con la autoría de quien sugirió.
	tx := e.jd.Land(e.p.JigdProject, "", "cambia tres", map[string]string{"a.txt": "uno\ndos\nTRES\n"})
	sg = suggestion("a.txt", tx, 3, "TRES", "ana", "Tres")
	out, err := e.svc.ApplySuggestionToChange(e.ctx, e.p, e.carmen, sg)
	if err != nil || out.Tx != tx+1 || out.Approval != "" {
		t.Fatalf("ApplySuggestionToChange: %+v %v", out, err)
	}
	s := e.show(out.Tx)
	if e.cat("", "a.txt") != "uno\ndos\nTres\n" || str(s.Human) != "ana" || str(s.MergedBy) != "local:"+e.jd.User || !strings.Contains(s.Motive, "aplicada por @carmen") {
		t.Fatalf("@%d: %q %+v", out.Tx, e.cat("", "a.txt"), s)
	}
	// La propia: sin autoría delegada.
	own := suggestion("a.txt", out.Tx, 1, "uno", "carmen", "Uno")
	if out, err = e.svc.ApplySuggestionToChange(e.ctx, e.p, e.carmen, own); err != nil || str(e.show(out.Tx).Human) != "carmen" || str(e.show(out.Tx).MergedBy) != "" {
		t.Fatalf("propia: %+v %v %+v", out, err, e.show(out.Tx))
	}

	// El tronco ya cambió esa línea: se dice y no se pisa.
	before := e.tip()
	if _, err := e.svc.ApplySuggestionToChange(e.ctx, e.p, e.carmen, suggestion("a.txt", tx, 3, "TRES", "ana", "otra")); err == nil || !proposals.IsUserError(err) {
		t.Fatalf("línea cambiada: %v", err)
	}
	for _, path := range []string{"../fuera", "/etc/passwd", "no-existe"} {
		if _, err := e.svc.ApplySuggestionToChange(e.ctx, e.p, e.carmen, suggestion(path, tx, 1, "uno", "ana", "x")); err == nil {
			t.Fatalf("%s: debía negarse", path)
		}
	}
	if e.tip() != before {
		t.Fatalf("no debía entrar nada: @%d", e.tip())
	}
	e.noBusyFolders("propuesta/1")
}

// Con el cupo de troncos lleno la propuesta se guarda, dice por qué no se prueba antes y se une igual.
func TestRealTrunkLimitFull(t *testing.T) {
	e := newRealEnv(t, map[string]string{"a.txt": "a\n", "b.txt": "b\n", "jig.toml": "[trunks]\nmax = 2\n"}, nil)
	first := e.propose("Ocupa el cupo", map[string]string{"a.txt": "A\n"})
	second := e.propose("Ya no cabe", map[string]string{"b.txt": "B\n"})
	checks, err := e.svc.Checks(e.ctx, e.p, second)
	if err != nil {
		t.Fatal(err)
	}
	var verde string
	for _, c := range checks {
		if c.Name == "verde" {
			verde = c.Detail
		}
	}
	if !strings.Contains(verde, "demasiadas propuestas abiertas") {
		t.Fatalf("la propuesta %d debía decir que no cabe su tronco: %+v (la %d sí lo tiene)", second.Number, checks, first.Number)
	}
	if res, err := e.svc.Merge(e.ctx, e.p, "/equipo/app", e.carmen, second.Number, revOf(e.ctx, e.svc, e.p, second.Number)); err != nil || res.Tx != 2 || e.cat("", "b.txt") != "B\n" {
		t.Fatalf("sin tronco corto se une igual: %+v %v", res, err)
	}
	e.noBusyFolders("propuesta/1")
}

// Una sugerencia sobre un cambio que toca una zona protegida queda esperando aprobación y entra al aprobarla.
func TestRealSuggestionHeldByZone(t *testing.T) {
	e := newRealEnv(t, map[string]string{
		"seg/clave.txt": "x\n",
		"jig.toml":      "[[approval.zones]]\nname = \"segura\"\npaths = [\"seg/**\"]\n",
	}, nil)
	sg := suggestion("seg/clave.txt", 1, 1, "x", "ana", "y")
	out, err := e.svc.ApplySuggestionToChange(e.ctx, e.p, e.carmen, sg)
	if err != nil || out.Approval == "" || out.Tx != 0 {
		t.Fatalf("debía quedar retenida: %+v %v", out, err)
	}
	if e.tip() != 1 || e.cat("", "seg/clave.txt") != "x\n" {
		t.Fatalf("no debía entrar todavía: @%d", e.tip())
	}
	e.noBusyFolders()
	e.jd.Call("approve", map[string]any{"project": e.p.JigdProject, "id": out.Approval, "by": "duena"})
	if e.tip() != 2 || e.cat("", "seg/clave.txt") != "y\n" || str(e.show(2).Human) != "ana" {
		t.Fatalf("tras aprobar debía entrar con la autoría de quien sugirió: @%d", e.tip())
	}
}
