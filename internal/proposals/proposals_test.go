package proposals_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"
	"sync/atomic"
	"testing"

	"golang.org/x/text/unicode/norm"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/proposals"
	"jighub/internal/store"
	"jighub/internal/trunks"
)

// fakeJig es un jigd de mentira: árboles por @N en memoria, y un `land` que recibe los archivos y los une en tres vías sobre la
// punta, como el contrato P16 de jig (aquí el choque es por archivo entero). No hay carpetas de trabajo.
type fakeJig struct {
	execs    map[string]bool          // «proyecto:ruta» con permiso de ejecución
	symlinks map[string]bool          // «proyecto:ruta» que es un enlace simbólico
	records  map[string][]jigd.Record // lo que devuelve `log` por proyecto
	t        *testing.T
	trees    map[string]map[uint64]map[string]string // proyecto -> tx -> ruta -> contenido
	tips     map[string]uint64
	reads    atomic.Int64 // lecturas de archivos pedidas (las pruebas piden a la vez)
	diffs    map[string]jigd.Diff
	landErr  error
	readErr  error            // jig caído al leer un archivo
	readErrs map[string]error // lo mismo, solo en esas rutas
	lastLand jigd.LandInput
	lands    []jigd.LandInput
	// beforeLand entra algo en principal justo antes del siguiente land (una carrera).
	beforeLand func()
	// beforeRead corre una vez dentro de la siguiente lectura de un archivo (un jig que tarda).
	beforeRead func()
	// holdBy hace que el próximo land lo retenga una zona protegida con esa aprobación (`A1`).
	holdBy    string
	approvals map[string]jigd.Approval
	// checkSkipped es lo que `land` contesta como motivo de no haber corrido el `check` (jig @234).
	checkSkipped string
}

// El jig de juguete tiene un `[scan]` que no se pudo leer: hay reglas y jighub frena (reglaclaves).
func (*fakeJig) ProjectInfo(context.Context, string) (jigd.Info, error) {
	return jigd.Info{Scan: []byte(`{"error":"jig.toml: [scan] no se entiende"}`)}, nil
}

func newFake(t *testing.T) *fakeJig {
	return &fakeJig{t: t, trees: map[string]map[uint64]map[string]string{}, tips: map[string]uint64{}, diffs: map[string]jigd.Diff{}, records: map[string][]jigd.Record{}}
}

func (f *fakeJig) seed(project string, files map[string]string) {
	f.tips[project]++
	if f.trees[project] == nil {
		f.trees[project] = map[uint64]map[string]string{}
	}
	cp := map[string]string{}
	for k, v := range files {
		cp[k] = v
	}
	f.trees[project][f.tips[project]] = cp
}

func (f *fakeJig) ReadFile(ctx context.Context, project string, tx uint64, path string, _ int64) ([]byte, jigd.CatInfo, error) {
	f.reads.Add(1)
	if slow := f.beforeRead; slow != nil {
		f.beforeRead = nil
		slow()
	}
	if f.readErr != nil {
		return nil, jigd.CatInfo{}, f.readErr
	}
	if err := f.readErrs[path]; err != nil {
		return nil, jigd.CatInfo{}, err
	}
	if t := jigd.TrunkOf(ctx); t != "" {
		project = tproj(t) // los troncos viven en el fake como proyectos aparte (troncos_test.go)
	}
	if tx == 0 {
		tx = f.tips[project]
	}
	c, ok := f.trees[project][tx][norm.NFC.String(path)] // jig normaliza las rutas que recibe
	if !ok {
		return nil, jigd.CatInfo{}, &jigd.Error{Op: "cat", Code: "NotFound", Message: "no existe " + path}
	}
	return []byte(c), jigd.CatInfo{Tx: tx, Path: path, Kind: "file", Size: int64(len(c)), Executable: f.execs[project+":"+path]}, nil
}
func (f *fakeJig) Tree(ctx context.Context, project string, tx uint64, dir string) (jigd.Tree, error) {
	if t := jigd.TrunkOf(ctx); t != "" {
		project = tproj(t)
	}
	if tx == 0 {
		tx = f.tips[project]
	}
	prefix := ""
	if dir != "" {
		prefix = dir + "/"
	}
	found := map[string]jigd.TreeEntry{}
	for p := range f.trees[project][tx] {
		rest, ok := strings.CutPrefix(p, prefix)
		if !ok {
			continue
		}
		name, _, nested := strings.Cut(rest, "/")
		e := found[name]
		e.Name, e.Path, e.Kind = name, prefix+name, "file"
		switch {
		case nested:
			e.Kind = "dir"
			e.Files++
		case f.symlinks[project+":"+p]:
			e.Kind = "symlink"
		}
		if !nested { // como jig: los archivos traen su hash y las carpetas no
			h := "h:" + f.trees[project][tx][p]
			e.Hash = &h
			if f.execs[project+":"+p] {
				e.Mode = "100755"
			}
		}
		found[name] = e
	}
	if len(found) == 0 && dir != "" {
		return jigd.Tree{}, &jigd.Error{Op: "tree", Code: "NotFound", Message: "no existe " + dir}
	}
	out := jigd.Tree{Project: project, Tx: tx, Path: dir}
	for _, name := range slices.Sorted(maps.Keys(found)) {
		out.Entries = append(out.Entries, found[name])
	}
	return out, nil
}

func (f *fakeJig) Log(ctx context.Context, project string, _, _ uint64, _ int) (jigd.LogResult, error) {
	if t := jigd.TrunkOf(ctx); t != "" {
		project = tproj(t)
	}
	return jigd.LogResult{Project: project, Tip: f.tips[project], Records: f.records[project]}, nil
}
func (f *fakeJig) DiffAll(_ context.Context, project string, _ any) (jigd.Diff, error) {
	return f.diffs[project], nil
}
func (f *fakeJig) DiffRange(_ context.Context, project string, _, _ uint64, _ string, _ bool) (jigd.Diff, error) {
	return f.diffs[project], nil
}

// entry es lo que un árbol tiene en una ruta; el hash vacío dice que no la tiene.
func entry(tree map[string]string, path string) (content, hash string) {
	c, ok := tree[path]
	if !ok {
		return "", ""
	}
	return c, "h:" + c
}

// merge aplica sobre tip lo que cambia de base a mine en las rutas dadas. Choca el archivo que la punta también cambió, distinto.
func merge(base, mine, tip map[string]string, paths []string) (map[string]string, []jigd.Conflict) {
	next := map[string]string{}
	for p, c := range tip {
		next[p] = c
	}
	var clashes []jigd.Conflict
	for _, p := range paths {
		_, b := entry(base, p)
		c, m := entry(mine, p)
		_, t := entry(tip, p)
		switch {
		case m == b:
		case t != b && t != m:
			clashes = append(clashes, jigd.Conflict{Path: p, BaseHash: b, MineHash: m, TheirsHash: t, Txs: []uint64{9}})
		case m == "":
			delete(next, p)
		default:
			next[p] = c
		}
	}
	return next, clashes
}

func conflictError(op string, d jigd.MergeConflict) error {
	raw, _ := json.Marshal(d)
	return &jigd.Error{Op: op, Code: "Conflict", Message: "el cambio choca con lo que entró después", Details: raw}
}

// hold retiene el siguiente cambio en una zona protegida, si la prueba lo pidió.
func (f *fakeJig) hold() (jigd.Landed, bool) {
	if f.holdBy == "" {
		return jigd.Landed{}, false
	}
	id := f.holdBy
	f.holdBy = ""
	if f.approvals == nil {
		f.approvals = map[string]jigd.Approval{}
	}
	f.approvals[id] = jigd.Approval{ID: id, State: "pending"}
	return jigd.Landed{Pending: json.RawMessage("true"), Approval: id}, true
}

func (f *fakeJig) Land(_ context.Context, in jigd.LandInput) (jigd.Landed, error) {
	f.lands = append(f.lands, in)
	if f.landErr != nil {
		return jigd.Landed{}, f.landErr
	}
	if race := f.beforeLand; race != nil {
		f.beforeLand = nil
		race()
	}
	project := in.Project
	if in.Trunk != "" {
		project = tproj(in.Trunk)
	}
	base, ok := f.trees[project][in.Base]
	if !ok || in.Motive == "" || in.Task == "" || in.Agent == "" || len(in.Files) == 0 {
		return jigd.Landed{}, &jigd.Error{Op: "land", Code: "InvalidArgument", Message: fmt.Sprintf("petición incompleta: %+v", in)}
	}
	mine := map[string]string{}
	for p, c := range base {
		mine[p] = c
	}
	var paths []string
	for _, file := range in.Files {
		if slices.Contains(paths, file.Path) {
			return jigd.Landed{}, &jigd.Error{Op: "land", Code: "InvalidArgument", Message: file.Path + " está dos veces en 'files'"}
		}
		paths = append(paths, file.Path)
		if !file.Delete {
			mine[file.Path] = string(file.Content)
		} else if _, had := base[file.Path]; !had {
			return jigd.Landed{}, &jigd.Error{Op: "land", Code: "NotFound", Message: "no hay archivo " + file.Path + " que borrar"}
		} else {
			delete(mine, file.Path)
		}
	}
	tip := f.trees[project][f.tips[project]]
	next, clashes := merge(base, mine, tip, paths)
	if len(clashes) > 0 {
		return jigd.Landed{}, conflictError("land", jigd.MergeConflict{Tip: f.tips[project], Conflicts: clashes})
	}
	if held, ok := f.hold(); ok {
		f.lastLand = in
		return held, nil
	}
	if maps.Equal(next, tip) {
		return jigd.Landed{NothingToLand: true}, nil
	}
	f.seed(project, next)
	f.lastLand = in
	return jigd.Landed{Landed: true, Tx: f.tips[project], CheckSkipped: f.checkSkipped}, nil
}
func (f *fakeJig) Approval(_ context.Context, _, id string) (jigd.Approval, error) {
	a, ok := f.approvals[id]
	if !ok {
		return jigd.Approval{}, &jigd.Error{Op: "approval", Code: "NotFound", Message: "no existe " + id}
	}
	return a, nil
}

// fakeJig solo no tiene cupo de troncos: sus propuestas se quedan sin tronco corto (trunkJig, en troncos_test.go, sí los tiene).
func (f *fakeJig) Trunks(context.Context, string) (jigd.TrunksResult, error) {
	return jigd.TrunksResult{}, nil
}
func (f *fakeJig) TrunkCreate(context.Context, string, jigd.TrunkCreateInput) error {
	return &jigd.Error{Op: "trunk_create", Code: "TrunkLimit", Message: "no caben más troncos"}
}
func (f *fakeJig) TrunkClose(context.Context, string, jigd.TrunkCloseInput) error { return nil }
func (f *fakeJig) CloseRetiredTrunk(context.Context, string, jigd.TrunkCloseInput) error {
	return nil
}
func (f *fakeJig) GraftRehearsal(context.Context, jigd.GraftInput) (jigd.Rehearsal, error) {
	return jigd.Rehearsal{DryRun: true, Clean: true}, nil
}

func (f *fakeJig) ActAsAllowed(context.Context, string) (bool, error) { return true, nil }

func (f *fakeJig) VerifyStatus(context.Context, string) (jigd.VerifyStatus, error) {
	return jigd.VerifyStatus{Enabled: true, Mode: "idle"}, nil
}

func (f *fakeJig) Graft(context.Context, jigd.GraftInput) (jigd.Grafted, error) {
	return jigd.Grafted{}, errors.New("sin troncos")
}

type noTrunks struct{}

func (noTrunks) Trunks(context.Context, string) (jigd.TrunksResult, error) {
	return jigd.TrunksResult{}, nil
}
func (noTrunks) TrunkCreate(context.Context, string, jigd.TrunkCreateInput) error { return nil }
func (noTrunks) TrunkClose(context.Context, string, jigd.TrunkCloseInput) error   { return nil }
func (noTrunks) Markers(context.Context, string) (jigd.MarkersResult, error) {
	return jigd.MarkersResult{}, nil
}
func (noTrunks) MarkCreate(context.Context, string, string, string, uint64, string, string) error {
	return nil
}
func (noTrunks) MarkDelete(context.Context, string, string, string, string) error       { return nil }
func (noTrunks) MarkMove(context.Context, string, string, uint64, string, string) error { return nil }

func TestProposalLifecycle(t *testing.T) {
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
	_ = q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: carmen.ID, Role: "maintainer"})

	fj := newFake(t)
	fj.seed("app", map[string]string{"README.md": "# app\n\nuna línea\n", "main.go": "package main\n\nfunc main() {\n\tprintln(\"hola\")\n}\n", "lib/util.go": "package lib\n"})
	cs := conv.New(pool, q)
	svc := proposals.New(pool, q, fj, cs, trunks.New(q, noTrunks{}))
	svc.SetAccess(authz.New(q))
	cs.Register(svc.Kind())

	// 1. Una propuesta con un archivo cambiado y uno nuevo.
	pr, err := svc.Create(ctx, p, ana, proposals.Input{
		Title: "Saludo en español", Body: "Cambia el saludo y añade una guía.",
		Files: []proposals.FileInput{
			{Path: "main.go", Content: []byte("package main\n\nfunc main() {\n\tprintln(\"hola, mundo\")\n}\n")},
			{Path: "docs/guia.md", Content: []byte("# Guía\n")},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if pr.Number != 1 || pr.State != "open" || pr.BaseTx != 1 || pr.Files != 2 || pr.Added != 2 || pr.Removed != 1 || pr.Author.Handle != "ana" {
		t.Fatalf("propuesta creada: %+v", pr)
	}
	cs2, _ := svc.Changes(ctx, pr, 0)
	if len(cs2) != 2 || cs2[0].Op != "modify" || !strings.Contains(cs2[0].Diff, "+\tprintln(\"hola, mundo\")") || cs2[1].Op != "add" {
		t.Fatalf("cambios: %+v", cs2)
	}
	if _, err := svc.Create(ctx, p, ana, proposals.Input{Title: "nada", Files: []proposals.FileInput{{Path: "README.md", Content: []byte("# app\n\nuna línea\n")}}}); !proposals.IsUserError(err) {
		t.Fatalf("una propuesta sin cambios se rechaza: %v", err)
	}
	if _, err := svc.Create(ctx, p, ana, proposals.Input{Title: "mala", Files: []proposals.FileInput{{Path: "../x", Content: []byte("x")}}}); !proposals.IsUserError(err) {
		t.Fatalf("ruta fuera del proyecto: %v", err)
	}

	// 2. Comprobaciones: entra limpia.
	checks, err := svc.Checks(ctx, p, pr)
	if err != nil || checks[0].Name != "aplica" || checks[0].State != "ok" {
		t.Fatalf("comprobaciones: %+v %v", checks, err)
	}

	// 3. El tronco avanza en otro archivo: sigue limpia, y «Rebase» sube la versión 2 sobre la punta.
	fj.seed("app", map[string]string{"README.md": "# app\n\nuna línea\notra\n", "main.go": "package main\n\nfunc main() {\n\tprintln(\"hola\")\n}\n", "lib/util.go": "package lib\n"})
	checks, _ = svc.Checks(ctx, p, pr)
	if checks[0].State != "ok" || !strings.Contains(checks[0].Detail, "@2") {
		t.Fatalf("tras avanzar el tronco: %+v", checks[0])
	}
	pr, err = svc.Rebase(ctx, p, ana, 1, revOf(ctx, svc, p, 1))
	if err != nil || pr.Rev != 2 || pr.BaseTx != 2 {
		t.Fatalf("rebase: %+v %v", pr, err)
	}
	revs, _ := svc.Revisions(ctx, pr)
	if len(revs) != 2 || revs[1].Note == "" {
		t.Fatalf("revisiones: %+v", revs)
	}

	// 4. Una propuesta por parche que choca con el tronco se rechaza al subirla.
	patch := "diff --git a/lib/util.go b/lib/util.go\n--- a/lib/util.go\n+++ b/lib/util.go\n@@ -1 +1,2 @@\n package lib\n+// util\n"
	pr2, err := svc.Create(ctx, p, carmen, proposals.Input{Title: "Comentario en util", Patch: patch})
	if err != nil || pr2.Number != 2 {
		t.Fatalf("parche: %+v %v", pr2, err)
	}
	// El tronco cambia util.go: la propuesta 2 ya no entra.
	fj.seed("app", map[string]string{"README.md": "# app\n\nuna línea\notra\n", "main.go": "package main\n\nfunc main() {\n\tprintln(\"hola\")\n}\n", "lib/util.go": "package otra\n"})
	checks, _ = svc.Checks(ctx, p, pr2)
	if checks[0].State != "fail" || !strings.Contains(checks[0].Detail, "1 archivo") || !strings.Contains(checks[0].Detail, proposals.NextStep) ||
		len(checks[0].Clashes) != 1 || checks[0].Clashes[0].Path != "lib/util.go" || checks[0].Clashes[0].Why == "" {
		t.Fatalf("debía chocar: %+v", checks[0])
	}
	var need *proposals.ErrNeedsUpdate
	if _, err := svc.Merge(ctx, p, "/equipo/app", carmen, 2, revOf(ctx, svc, p, 2)); !errors.As(err, &need) || need.Clashes[0].Path != "lib/util.go" {
		t.Fatalf("unir una que choca: %v", err)
	}

	// 5. Unir la 1: entra como un land del miembro, con el autor en las notas; queda constancia y el injerto.
	res, err := svc.Merge(ctx, p, "/equipo/app", carmen, 1, revOf(ctx, svc, p, 1))
	if err != nil || res.Tx != 4 {
		t.Fatalf("unir: %+v %v", res, err)
	}
	if fj.lastLand.Agent != "carmen" || !strings.Contains(fj.lastLand.Notes, "Autor original: @ana.") || strings.Contains(fj.lastLand.Notes, "Ana Pérez") || fj.lastLand.Author != "ana" ||
		!strings.Contains(fj.lastLand.Motive, "propuesta #1 de @ana") {
		t.Fatalf("land: %+v", fj.lastLand)
	}
	// jig no se reescribe: ni el título ni la descripción, que se pueden eliminar, van en el motivo o en las notas.
	if copied := fj.lastLand.Motive + fj.lastLand.Notes; strings.Contains(copied, "Saludo en español") || strings.Contains(copied, "Cambia el saludo") {
		t.Fatalf("land con texto de la propuesta: %+v", fj.lastLand)
	}
	got, _ := svc.Get(ctx, p, 1)
	if got.State != "merged" || got.MergedTx != 4 || got.MergedBy != "carmen" || got.Authorship != "delegated" {
		t.Fatalf("estado tras unir: %+v", got)
	}
	tree := fj.trees["app"][4]
	if !strings.Contains(tree["main.go"], "hola, mundo") || tree["docs/guia.md"] != "# Guía\n" || !strings.Contains(tree["README.md"], "otra") {
		t.Fatalf("árbol tras unir: %v", tree)
	}
	if _, err := svc.Merge(ctx, p, "", carmen, 1, revOf(ctx, svc, p, 1)); !proposals.IsUserError(err) {
		t.Fatalf("no se une dos veces: %v", err)
	}
	mergedAt, _ := svc.MergedAt(ctx, p, []uint64{4, 5})
	if mergedAt[4].Number != 1 {
		t.Fatalf("MergedAt: %+v", mergedAt)
	}

	// 6. Cerrar y reabrir.
	if err := svc.Close(ctx, p, carmen, 2, "manual", "choca"); err != nil {
		t.Fatal(err)
	}
	if g, _ := svc.Get(ctx, p, 2); g.State != "closed" || g.CloseReason != "manual" {
		t.Fatalf("cerrada: %+v", g)
	}
	if err := svc.Reopen(ctx, p, authz.ActorOf(carmen), 2); err != nil {
		t.Fatal(err)
	}
	if err := svc.Reopen(ctx, p, authz.ActorOf(carmen), 1); !proposals.IsUserError(err) {
		t.Fatalf("una unida no se reabre: %v", err)
	}
	list, _ := svc.List(ctx, p, proposals.ListFilter{State: "open"})
	if len(list) != 1 || list[0].Number != 2 {
		t.Fatalf("lista de abiertas: %+v", list)
	}
	o, m, c, _ := svc.Counts(ctx, p)
	if o != 1 || m != 1 || c != 0 {
		t.Fatalf("conteos: %d %d %d", o, m, c)
	}

	// 7. Un agente sin responsable no propone.
	bot := store.User{ID: ana.ID, Handle: "robot", Kind: "agent"}
	if _, err := svc.Create(ctx, p, bot, proposals.Input{Title: "x", Files: []proposals.FileInput{{Path: "a", Content: []byte("a")}}}); !proposals.IsUserError(err) {
		t.Fatalf("agente sin responsable: %v", err)
	}
}

func TestProposalFromOtherProject(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	org, _ := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	orig, _ := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "app", Name: "app", JigdProject: "app", Visibility: "public"})
	fork, _ := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "app-ana", Name: "app-ana", JigdProject: "app-ana", Visibility: "public"})
	ana, _ := q.CreateUser(ctx, store.CreateUserParams{Handle: "ana", DisplayName: "Ana"})
	fj := newFake(t)
	fj.seed("app", map[string]string{"a.txt": "1\n2\n3\n"})
	// El derivado se cortó en @1 (igual que el original) y en @4 cambió a.txt y añadió nuevo.txt.
	if err := q.SetProjectOrigin(ctx, store.SetProjectOriginParams{ID: fork.ID, OriginProjectID: &orig.ID}); err != nil {
		t.Fatal(err)
	}
	fork.OriginProjectID = &orig.ID
	fj.seed("app-ana", map[string]string{"a.txt": "1\n2\n3\n"})
	for range 3 {
		fj.seed("app-ana", map[string]string{"a.txt": "1\ndos\n3\n", "nuevo.txt": "hola\n"})
	}
	fj.diffs["app-ana"] = jigd.Diff{Files: []jigd.FileDiff{
		{Path: "a.txt", Op: "modify", Diff: "@@ -1,3 +1,3 @@\n 1\n-2\n+dos\n 3\n"},
		{Path: "nuevo.txt", Op: "add", Diff: "@@ -0,0 +1 @@\n+hola\n"},
	}}
	// En el derivado, el @3 entró por una propuesta en la que dora puso algo; en el @4 hay una sugerencia editada por gil; y el
	// agente de la organización del @2 lo lanzó fede.
	bot, err := q.CreateAgent(ctx, store.CreateAgentParams{Handle: "bot-org", DisplayName: "Bot", ResponsibleOrgID: &org.ID})
	if err != nil {
		t.Fatal(err)
	}
	fede, _ := q.CreateUser(ctx, store.CreateUserParams{Handle: "fede", DisplayName: "Fede"})
	if _, err := q.CreateToken(ctx, store.CreateTokenParams{UserID: bot.ID, Name: "ci", Prefix: "jh_prueba", TokenHash: []byte("hash-de-prueba"),
		Permissions: []string{"project.land"}, CreatedBy: &fede.ID, ExpiresAt: pgtype.Timestamptz{Time: time.Now().Add(time.Hour), Valid: true}}); err != nil {
		t.Fatal(err)
	}
	fj.records = map[string][]jigd.Record{"app-ana": {{Tx: 4, Agent: "beto", Motive: "Aplica la sugerencia de @beto en a.txt:2 (comentada en @1, aplicada por @beto), editada por @gil"},
		{Tx: 2, Agent: "bot-org"}, {Tx: 2, Agent: "carla/sub", Responsible: &jigd.Responsibility{Kind: "user", ID: "user:" + ana.ID.String()}}}}
	cs := conv.New(pool, q)
	svc := proposals.New(pool, q, fj, cs, nil)
	cs.Register(svc.Kind())
	there, err := svc.Create(ctx, fork, ana, proposals.Input{Title: "Allí", Files: []proposals.FileInput{{Path: "z.txt", Content: []byte("z\n")}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "UPDATE proposals SET merged_tx = 3, contributors = array_append(contributors, 'dora') WHERE id = $1", there.ID); err != nil {
		t.Fatal(err)
	}
	pr, err := svc.Create(ctx, orig, ana, proposals.Input{Title: "Del derivado", Source: &proposals.SourceInput{Project: fork, From: 1, To: 4}})
	if err != nil {
		t.Fatal(err)
	}
	if pr.Source == nil || pr.Source.From != 1 || pr.Source.To != 4 || pr.Files != 2 {
		t.Fatalf("entre proyectos: %+v", pr)
	}
	// Quienes escribieron los cambios traídos constan: ninguno los aprueba luego.
	var contributors []string
	if err := pool.QueryRow(ctx, "SELECT contributors FROM proposals WHERE id = $1", pr.ID).Scan(&contributors); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"beto", "carla/sub", "user:" + ana.ID.String(), "dora", "gil", "user:" + fede.ID.String()} {
		if !slices.Contains(contributors, want) {
			t.Fatalf("falta %q entre quienes pusieron algo: %v", want, contributors)
		}
	}
	chs, _ := svc.Changes(ctx, pr, 0)
	names := []string{chs[0].Path, chs[1].Path}
	sort.Strings(names)
	if names[0] != "a.txt" || names[1] != "nuevo.txt" {
		t.Fatalf("archivos: %v", names)
	}
}

// Traer lo nuevo del original al derivado, a tres vías: lo que ya está se salta, lo que cambió cada uno se mezcla y el choque se
// rechaza con su ruta. Entre proyectos sin relación no se trae ni se propone.
func TestProposalFromOrigin(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	org, _ := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	ensure := func(slug string) store.Project {
		p, err := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: slug, Name: slug, JigdProject: slug, Visibility: "public"})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	orig, fork, other := ensure("app"), ensure("app-ana"), ensure("otro")
	if err := q.SetProjectOrigin(ctx, store.SetProjectOriginParams{ID: fork.ID, OriginProjectID: &orig.ID}); err != nil {
		t.Fatal(err)
	}
	fork.OriginProjectID = &orig.ID
	ana, _ := q.CreateUser(ctx, store.CreateUserParams{Handle: "ana", DisplayName: "Ana"})
	fj := newFake(t)
	fj.seed("app", map[string]string{"a": "1\n2\n3\n", "igual": "x\n", "choca": "x\n"})
	fj.seed("app", map[string]string{"a": "1\n2\ntres\n", "igual": "y\n", "choca": "del original\n"})
	fj.seed("app-ana", map[string]string{"a": "uno\n2\n3\n", "igual": "y\n", "choca": "x\n"})
	fj.diffs["app"] = jigd.Diff{Files: []jigd.FileDiff{{Path: "a", Op: "modify"}, {Path: "igual", Op: "modify"}, {Path: "choca", Op: "modify"}}}
	cs := conv.New(pool, q)
	svc := proposals.New(pool, q, fj, cs, nil)
	cs.Register(svc.Kind())
	in := proposals.Input{Title: "Traer", Source: &proposals.SourceInput{Project: orig, From: 1, To: 2}}
	pr, err := svc.Create(ctx, fork, ana, in)
	if err != nil {
		t.Fatal(err)
	}
	chs, _ := svc.Changes(ctx, pr, 0)
	var names []string
	for _, c := range chs {
		names = append(names, c.Path)
	}
	sort.Strings(names)
	// «igual» ya estaba; «a» mezcla los dos cambios; «choca» no lo tocó el derivado y entra.
	if strings.Join(names, " ") != "a choca" {
		t.Fatalf("archivos: %v", names)
	}
	fj.seed("app-ana", map[string]string{"a": "uno\n2\n3\n", "igual": "y\n", "choca": "del derivado\n"})
	if _, err := svc.Create(ctx, fork, ana, in); !proposals.IsUserError(err) || !strings.Contains(err.Error(), "choca") {
		t.Fatalf("choque: %v", err)
	}
	// Una fila en duda no trae ni recibe.
	doubt := int64(5)
	heldOrig, heldFork := orig, fork
	heldOrig.JigdDoubtMs, heldFork.JigdDoubtMs = &doubt, &doubt
	for _, c := range []struct{ to, from store.Project }{{fork, heldOrig}, {heldFork, orig}} {
		in.Source = &proposals.SourceInput{Project: c.from, From: 1, To: 2}
		if _, err := svc.Create(ctx, c.to, ana, in); !proposals.IsUserError(err) || !strings.Contains(err.Error(), "hasta decidir") {
			t.Fatalf("en duda: %v", err)
		}
	}
	for _, src := range []store.Project{other, fork} {
		in.Source = &proposals.SourceInput{Project: src, From: 1, To: 2}
		if _, err := svc.Create(ctx, fork, ana, in); !proposals.IsUserError(err) {
			t.Fatalf("sin relación (%s): %v", src.Slug, err)
		}
	}
}

// newEnv arma un proyecto con dos personas y un tronco con tres archivos.
func newEnv(t *testing.T) (context.Context, *proposals.Service, store.Project, *fakeJig, store.User, store.User, *pgxpool.Pool) {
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
	fj := newFake(t)
	fj.seed("app", map[string]string{"README.md": "# app\n", "main.go": "package main\n", "lib/util.go": "package lib\n"})
	cs := conv.New(pool, q)
	svc := proposals.New(pool, q, fj, cs, trunks.New(q, noTrunks{}))
	svc.SetAccess(authz.New(q))
	cs.Register(svc.Kind())
	return ctx, svc, p, fj, ana, carmen, pool
}

func readme(extra string) proposals.Input {
	return proposals.Input{Title: "Cambia el README " + extra, Files: []proposals.FileInput{{Path: "README.md", Content: []byte("# app\n" + extra + "\n")}}}
}

func TestUnirDiceSiEntroSinComprobar(t *testing.T) {
	ctx, svc, p, fj, ana, carmen, pool := newEnv(t)
	setRole(t, store.New(pool), p, carmen, "maintainer")
	pr, err := svc.Create(ctx, p, ana, readme("sin comprobar"))
	if err != nil {
		t.Fatal(err)
	}
	fj.checkSkipped = "host_only"
	res, err := svc.Merge(ctx, p, "/equipo/app", carmen, pr.Number, revOf(ctx, svc, p, pr.Number))
	if err != nil || res.SinCheck != "host_only" {
		t.Fatalf("Merge: %+v %v", res, err)
	}
}

func TestProposalDraft(t *testing.T) {
	ctx, svc, p, fj, ana, carmen, pool := newEnv(t)
	setRole(t, store.New(pool), p, carmen, "maintainer") // unir pide poder hacer land
	in := readme("borrador")
	in.Draft = true
	pr, err := svc.Create(ctx, p, ana, in)
	if err != nil || !pr.Draft || pr.Visible() != proposals.StateDraft || pr.State != proposals.StateOpen {
		t.Fatalf("borrador: %+v %v", pr, err)
	}
	if _, err := svc.Merge(ctx, p, "/equipo/app", carmen, pr.Number, revOf(ctx, svc, p, pr.Number)); !proposals.IsUserError(err) || !strings.Contains(err.Error(), "borrador") {
		t.Fatalf("un borrador no se une: %v", err)
	}
	// La lista distingue borradores de listas; «abiertas» incluye las dos.
	ready, _ := svc.Create(ctx, p, ana, readme("lista"))
	res, _ := svc.Search(ctx, p, proposals.ParseQuery("is:borrador"))
	if len(res.Items) != 1 || res.Items[0].Number != pr.Number || res.Open != 1 {
		t.Fatalf("is:borrador: %+v", res)
	}
	res, _ = svc.Search(ctx, p, proposals.ParseQuery("is:lista"))
	if len(res.Items) != 1 || res.Items[0].Number != ready.Number {
		t.Fatalf("is:lista: %+v", res)
	}
	res, _ = svc.Search(ctx, p, proposals.ParseQuery("is:abierta"))
	if len(res.Items) != 2 {
		t.Fatalf("is:abierta: %+v", res)
	}
	// Marcarla lista (y que no se pueda dos veces); volver a borrador.
	if err := svc.MarkReady(ctx, p, ana, pr.Number); err != nil {
		t.Fatal(err)
	}
	if err := svc.MarkReady(ctx, p, ana, pr.Number); !proposals.IsUserError(err) {
		t.Fatalf("ya no es borrador: %v", err)
	}
	if got, _ := svc.Get(ctx, p, pr.Number); got.Draft {
		t.Fatalf("debía quedar lista: %+v", got)
	}
	if err := svc.MarkDraft(ctx, p, ana, pr.Number); err != nil {
		t.Fatal(err)
	}
	if got, _ := svc.Get(ctx, p, pr.Number); !got.Draft {
		t.Fatalf("debía volver a borrador: %+v", got)
	}
	if err := svc.MarkReady(ctx, p, ana, pr.Number); err != nil {
		t.Fatal(err)
	}
	// Con «Unir» en marcha no se puede devolver a borrador: diría que sí y entraría igual.
	var during error
	fj.beforeLand = func() { during = svc.MarkDraft(ctx, p, ana, pr.Number) }
	if res, err := svc.Merge(ctx, p, "/equipo/app", carmen, pr.Number, revOf(ctx, svc, p, pr.Number)); err != nil || res.Tx == 0 {
		t.Fatalf("una lista se une: %+v %v", res, err)
	}
	if !proposals.IsUserError(during) {
		t.Fatalf("borrador durante la unión: %v", during)
	}
	// Ya unida: no es borrador ni se puede devolver.
	if err := svc.MarkDraft(ctx, p, ana, pr.Number); !proposals.IsUserError(err) {
		t.Fatalf("una unida no vuelve a borrador: %v", err)
	}
}

func TestProposalSearch(t *testing.T) {
	ctx, svc, p, fj, ana, carmen, pool := newEnv(t)
	a, _ := svc.Create(ctx, p, ana, proposals.Input{Title: "Saludo en español", Body: "Traduce el mensaje de bienvenida", Files: []proposals.FileInput{{Path: "main.go", Content: []byte("package main\n// hola\n")}}})
	b, _ := svc.Create(ctx, p, carmen, readme("guía"))
	c, _ := svc.Create(ctx, p, carmen, proposals.Input{Title: "Util", Files: []proposals.FileInput{{Path: "lib/util.go", Content: []byte("package lib\n// util\n")}}})
	titles := func(q string) []int {
		res, err := svc.Search(ctx, p, proposals.ParseQuery(q))
		if err != nil {
			t.Fatal(err)
		}
		var out []int
		for _, it := range res.Items {
			out = append(out, it.Number)
		}
		return out
	}
	same := func(got, want []int) bool {
		if len(got) != len(want) {
			return false
		}
		for i := range got {
			if got[i] != want[i] {
				return false
			}
		}
		return true
	}
	if got := titles("autor:carmen"); !same(got, []int{c.Number, b.Number}) {
		t.Fatalf("autor:carmen %v", got)
	}
	if got := titles("autor:yo"); len(got) != 0 {
		t.Fatalf("autor:yo sin Me no encuentra: %v", got)
	}
	res, _ := svc.Search(ctx, p, proposals.Query{Author: "yo", Me: "ana"})
	if len(res.Items) != 1 || res.Items[0].Number != a.Number {
		t.Fatalf("autor:yo con Me: %+v", res.Items)
	}
	// Texto: título y descripción, sin distinguir mayúsculas.
	if got := titles("SALUDO"); !same(got, []int{a.Number}) {
		t.Fatalf("texto en el título: %v", got)
	}
	if got := titles("bienvenida"); !same(got, []int{a.Number}) {
		t.Fatalf("texto en la descripción: %v", got)
	}
	if got := titles("#2"); !same(got, []int{b.Number}) {
		t.Fatalf("por número: %v", got)
	}
	// Orden.
	if got := titles("orden:antiguas"); !same(got, []int{a.Number, b.Number, c.Number}) {
		t.Fatalf("antiguas: %v", got)
	}
	if got := titles(""); !same(got, []int{c.Number, b.Number, a.Number}) {
		t.Fatalf("recientes: %v", got)
	}
	// Comentarios: «sin revisar» = nadie más que la autora comentó; «comentadas» y el orden por comentarios salen de ahí.
	cs := conv.New(pool, store.New(pool))
	cs.Register(svc.Kind())
	sub := proposals.Subject(svc.Project(ctx, p), b.Number)
	if _, err := cs.AddComment(ctx, sub, conv.User(carmen.ID, "carmen"), conv.CommentInput{Body: "me falta una prueba"}); err != nil {
		t.Fatal(err)
	}
	if got := titles("is:sin-revisar"); !same(got, []int{c.Number, b.Number, a.Number}) {
		t.Fatalf("la autora comentando en la suya no la revisa: %v", got)
	}
	if _, err := cs.AddComment(ctx, sub, conv.User(ana.ID, "ana"), conv.CommentInput{Body: "buena idea"}); err != nil {
		t.Fatal(err)
	}
	if got := titles("is:sin-revisar"); !same(got, []int{c.Number, a.Number}) {
		t.Fatalf("is:sin-revisar tras un comentario ajeno: %v", got)
	}
	if got := titles("is:comentada"); !same(got, []int{b.Number}) {
		t.Fatalf("is:comentada: %v", got)
	}
	if got := titles("orden:comentadas"); got[0] != b.Number {
		t.Fatalf("orden:comentadas: %v", got)
	}
	if got := titles("orden:actividad"); got[0] != b.Number {
		t.Fatalf("orden:actividad: %v", got)
	}
	// Una etiqueta que no existe no devuelve nada y avisa.
	res, _ = svc.Search(ctx, p, proposals.ParseQuery("etiqueta:nada"))
	if len(res.Items) != 0 {
		t.Fatalf("etiqueta inexistente: %+v", res)
	}
	// Necesitan ponerse al día: el tronco cambia lo que toca la propuesta c y se recalculan las comprobaciones.
	fj.seed("app", map[string]string{"README.md": "# app\n", "main.go": "package main\n", "lib/util.go": "package otra\n"})
	changed, err := svc.RefreshChecks(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	if !same(titles("is:desactualizada"), []int{c.Number}) {
		t.Fatalf("is:desactualizada: %v (cambiaron %v)", titles("is:desactualizada"), changed)
	}
	found := false
	for _, n := range changed {
		found = found || n == c.Number
	}
	if !found {
		t.Fatalf("RefreshChecks debía avisar de la #%d: %v", c.Number, changed)
	}
	// Paginación: el total y las páginas salen de los filtros.
	res, _ = svc.Search(ctx, p, proposals.Query{Limit: 2})
	if res.Total != 3 || res.Pages != 2 || len(res.Items) != 2 {
		t.Fatalf("paginación: %+v", res)
	}
	res, _ = svc.Search(ctx, p, proposals.Query{Limit: 2, Page: 2})
	if len(res.Items) != 1 {
		t.Fatalf("página 2: %+v", res)
	}
}

func TestQueryRoundTrip(t *testing.T) {
	q := proposals.ParseQuery(`is:abierta etiqueta:"buen primer cambio" autor:ana is:agente is:sin-revisar orden:comentadas el login`)
	if q.State != "open" || len(q.Labels) != 1 || q.Labels[0] != "buen primer cambio" || q.Author != "ana" || q.AuthorKind != "agent" || q.Review != "sin-revisar" || q.Sort != "comentadas" || q.Text != "el login" {
		t.Fatalf("lectura: %+v", q)
	}
	again := proposals.ParseQuery(q.String())
	if again.String() != q.String() {
		t.Fatalf("no vuelve igual: %q vs %q", again.String(), q.String())
	}
	if d := proposals.ParseQuery("is:borrador"); d.State != "open" || d.Draft != "borrador" {
		t.Fatalf("is:borrador: %+v", d)
	}
	if st := proposals.ParseQuery("is:desactualizada"); !st.Stale || st.State != "open" {
		t.Fatalf("is:desactualizada: %+v", st)
	}
}

func TestReconcileZoneApproval(t *testing.T) {
	ctx, svc, p, fj, ana, carmen, pool := newEnv(t)
	setRole(t, store.New(pool), p, carmen, "maintainer") // unir pide poder hacer land
	pr, _ := svc.Create(ctx, p, ana, readme("zona"))

	// Una zona protegida retiene el land: la propuesta guarda el id de la aprobación y no se une dos veces ni se cierra.
	fj.holdBy = "A1"
	res, err := svc.Merge(ctx, p, "/equipo/app", carmen, pr.Number, revOf(ctx, svc, p, pr.Number))
	if err != nil || !res.Pending || res.Detail != "A1" {
		t.Fatalf("unir con zona: %+v %v", res, err)
	}
	got, _ := svc.Get(ctx, p, pr.Number)
	if got.State != "open" || got.PendingApproval != "A1" || got.PendingBy != "carmen" {
		t.Fatalf("propuesta con aprobación pendiente: %+v", got)
	}
	if _, err := svc.Merge(ctx, p, "/equipo/app", carmen, pr.Number, revOf(ctx, svc, p, pr.Number)); !proposals.IsUserError(err) || !strings.Contains(err.Error(), "esperando la aprobación") || strings.Contains(err.Error(), "A1") {
		t.Fatalf("no se une mientras espera, y sin el número de la aprobación: %v", err)
	}
	if err := svc.Close(ctx, p, carmen, pr.Number, "manual", ""); !proposals.IsUserError(err) {
		t.Fatalf("no se cierra mientras espera: %v", err)
	}
	if res, _ := svc.Search(ctx, p, proposals.ParseQuery("is:lista")); len(res.Items) != 0 {
		t.Fatalf("una que espera aprobación no está «lista para unir»: %+v", res.Items)
	}
	checks, _ := svc.Checks(ctx, p, got)
	hasWait := false
	for _, c := range checks {
		hasWait = hasWait || (c.Name == "aprobacion" && c.State == "pending")
	}
	if !hasWait {
		t.Fatalf("la franja debe decir que espera: %+v", checks)
	}

	// Mientras jig no decide, no pasa nada.
	if changed, err := svc.Reconcile(ctx, p); err != nil || len(changed) != 0 {
		t.Fatalf("pendiente: %v %v", changed, err)
	}

	// Se rechaza: vuelve a abierta, sin aprobación, con su evento, y se puede unir de nuevo.
	fj.approvals["A1"] = jigd.Approval{ID: "A1", State: "rejected", Decision: &jigd.ApprovalDecision{By: "dueña", Reason: "toca el núcleo"}}
	changed, err := svc.Reconcile(ctx, p)
	if err != nil || len(changed) != 1 || changed[0] != pr.Number {
		t.Fatalf("rechazada: %v %v", changed, err)
	}
	got, _ = svc.Get(ctx, p, pr.Number)
	if got.State != "open" || got.PendingApproval != "" {
		t.Fatalf("tras rechazar: %+v", got)
	}
	var kinds []string
	rows, _ := pool.Query(ctx, "select data->>'reason' from conv_events where subject_kind = 'proposal' and kind = 'proposal_merge_rejected'")
	for rows.Next() {
		var r string
		_ = rows.Scan(&r)
		kinds = append(kinds, r)
	}
	if len(kinds) != 1 || kinds[0] != "toca el núcleo" {
		t.Fatalf("evento de rechazo: %v", kinds)
	}
	// En la línea de tiempo, quien no es miembro ve que se rechazó, no quién, ni el número, ni el motivo; la autora sí ve el motivo.
	o, err := store.New(pool).GetOrgBySlug(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	sub := proposals.Subject(conv.Project{ID: p.ID, OrgID: o.ID, OrgSlug: o.Slug, Slug: p.Slug}, pr.Number)
	cs := conv.New(pool, store.New(pool))
	cs.Register(svc.Kind())
	for _, c := range []struct {
		who            string
		v              conv.Viewer
		id, by, reason string
	}{
		{"miembro", conv.Viewer{Member: true}, "A1", "dueña", "toca el núcleo"},
		{"autora no miembro", conv.Viewer{ProposalAuthor: true}, "", "", "toca el núcleo"},
		{"tercero", conv.Viewer{}, "", "", ""},
	} {
		cv, err := cs.Load(ctx, sub, c.v)
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, e := range cv.Entries {
			if e.Event == nil || e.Event.Kind != "proposal_merge_rejected" {
				continue
			}
			found = true
			if d := e.Event.Data; d["approval"] != c.id || d["by"] != c.by || d["reason"] != c.reason || e.Event.At.IsZero() {
				t.Errorf("%s: %v", c.who, d)
			}
		}
		if !found {
			t.Errorf("%s: falta el evento de rechazo", c.who)
		}
	}

	// Segundo intento: otra aprobación, esta vez se aprueba y entra como @N.
	fj.holdBy = "A2"
	if res, err := svc.Merge(ctx, p, "/equipo/app", carmen, pr.Number, revOf(ctx, svc, p, pr.Number)); err != nil || !res.Pending {
		t.Fatalf("segundo intento: %+v %v", res, err)
	}
	tx := fj.tips["app"] + 1
	fj.seed("app", map[string]string{"README.md": "# app\nzona\n", "main.go": "package main\n", "lib/util.go": "package lib\n"})
	fj.approvals["A2"] = jigd.Approval{ID: "A2", State: "landed", Tx: &tx, Decision: &jigd.ApprovalDecision{By: "dueña"}}
	changed, err = svc.Reconcile(ctx, p)
	if err != nil || len(changed) != 1 {
		t.Fatalf("aprobada: %v %v", changed, err)
	}
	got, _ = svc.Get(ctx, p, pr.Number)
	if got.State != "merged" || got.MergedTx != fj.tips["app"] || got.MergedBy != "carmen" || got.PendingApproval != "" || got.Authorship != "delegated" {
		t.Fatalf("tras aprobar: %+v (tx %d)", got, tx)
	}
	if again, _ := svc.Reconcile(ctx, p); len(again) != 0 {
		t.Fatalf("no se resuelve dos veces: %v", again)
	}

	// Aprobada pero bloqueada (choque): vuelve a abierta con su mensaje.
	pr2, _ := svc.Create(ctx, p, ana, proposals.Input{Title: "Otra", Files: []proposals.FileInput{{Path: "main.go", Content: []byte("package main\n// x\n")}}})
	fj.holdBy = "A3"
	if _, err := svc.Merge(ctx, p, "/equipo/app", carmen, pr2.Number, revOf(ctx, svc, p, pr2.Number)); err != nil {
		t.Fatal(err)
	}
	fj.approvals["A3"] = jigd.Approval{ID: "A3", State: "blocked", Report: json.RawMessage(`{"code":"Conflict","message":"choca en main.go"}`)}
	if changed, _ := svc.Reconcile(ctx, p); len(changed) != 1 {
		t.Fatalf("bloqueada: %v", changed)
	}
	if g, _ := svc.Get(ctx, p, pr2.Number); g.State != "open" || g.PendingApproval != "" {
		t.Fatalf("tras bloquear: %+v", g)
	}
}
