package jigd_test

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"lukechampine.com/blake3"

	"jighub/internal/jigd"
	"jighub/internal/jigdtest"
)

// realToml enciende lo que las lecturas del cliente enseñan: verificador (pasa salvo que exista BAD), troncos y una zona con
// aprobación.
const realToml = `[commands]
check = "true"
test = "true"

[verify]
enabled = true
mode = "manual"
command = "sh -c 'test ! -e BAD'"
timeout_s = 60
min_pause_s = 1

[trunks]
max = 3

[approval]
[[approval.zones]]
name = "pagos"
paths = ["pagos/**"]
`

// verified pide la verificación completa del tronco y espera a que el verificador termine con él.
func verified(t *testing.T, jd *jigdtest.Server, project, trunk string) {
	t.Helper()
	args := func() map[string]any {
		a := map[string]any{"project": project}
		if trunk != "" {
			a["trunk"] = trunk
		}
		return a
	}
	full := args()
	full["full"] = true
	jd.Call("verify_now", full)
	c := jigd.New(jd.Socket)
	deadline := time.Now().Add(30 * time.Second)
	for {
		v, err := c.VerifyFull(jigd.WithTrunk(context.Background(), trunk), project)
		if err != nil {
			t.Fatalf("verify_status: %v", err)
		}
		if on, _, _ := v.Running(); !on && v.Unverified == 0 && v.Green != nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("el verificador no terminó: %+v\n%s", v, jd.Log())
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// TestRealReads pasa cada lectura del cliente por un jigd real, en `principal` y en otro tronco: lo que no coincida con los tipos
// de este paquete falla aquí.
func TestRealReads(t *testing.T) {
	jd := jigdtest.Start(t)
	p := jd.NewProject(map[string]string{"jig.toml": realToml, "README.md": "# demo\n\nhola\n", "src/a.go": "package src\n"})
	c := jigd.New(jd.Socket)
	ctx := context.Background()

	jd.Land(p, "", "segundo", map[string]string{"src/a.go": "package src\n\n// dos\n"})
	verified(t, jd, p, "")
	if err := c.TrunkCreate(ctx, p, jigd.TrunkCreateInput{Name: "v1", Purpose: "versión uno", Origin: "principal@2", By: "ana"}); err != nil {
		t.Fatal(err)
	}
	jd.Land(p, "v1", "cambio en v1", map[string]string{"src/b.go": "package src\n"})
	verified(t, jd, p, "v1")
	// Un cambio que falla: el verificador lo revierte y quedan las formas de una corrida roja y de una reversión.
	jd.Land(p, "", "rompe", map[string]string{"BAD": "x\n"})
	jd.Call("verify_now", map[string]any{"project": p, "full": true})
	deadline := time.Now().Add(30 * time.Second)
	for {
		if v, err := c.VerifyStatus(ctx, p); err == nil && len(v.Reverts) > 0 && v.Unverified == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("no hubo reversión\n%s", jd.Log())
		}
		time.Sleep(100 * time.Millisecond)
	}

	for _, trunk := range []string{"", "v1"} {
		t.Run("tronco "+trunk, func(t *testing.T) {
			ctx := jigd.WithTrunk(ctx, trunk)
			lg, err := c.Log(ctx, p, 0, 0, 10)
			if err != nil || lg.Tip < 2 || len(lg.Records) < 2 || lg.Records[0].Tx != lg.Tip {
				t.Fatalf("log: %+v %v", lg, err)
			}
			if _, err := c.Log(ctx, p, 1, 2, 10); err != nil {
				t.Fatalf("log con tramo: %v", err)
			}
			path := "src/a.go"
			if trunk == "v1" {
				path = "src/b.go"
			}
			if f, err := c.LogFiltered(ctx, p, path, "", "", 10); err != nil || len(f.Records) == 0 {
				t.Fatalf("log filtrado: %+v %v", f, err)
			}
			if q, err := c.LogQuery(ctx, p, jigd.LogQuery{Path: path, Limit: 1}); err != nil || len(q.Records) != 1 {
				t.Fatalf("log combinado: %+v %v", q, err)
			}
			for tx := uint64(1); tx <= lg.Tip; tx++ {
				sh, err := c.Show(ctx, p, tx)
				if err != nil || sh.Tx != tx {
					t.Fatalf("show @%d: %+v %v", tx, sh, err)
				}
				if _, err := c.DiffStat(ctx, p, tx); err != nil {
					t.Fatalf("diff stat @%d: %v", tx, err)
				}
				if _, err := c.DiffTx(ctx, p, tx, ""); err != nil {
					t.Fatalf("diff @%d: %v", tx, err)
				}
				if cov, err := c.Tests(ctx, p, tx); err != nil || cov.Position == "" {
					t.Fatalf("tests @%d: %+v %v", tx, cov, err)
				}
			}
			if d, err := c.DiffAll(ctx, p, lg.Tip); err != nil || d.Label.Kind == "" {
				t.Fatalf("diff completo: %+v %v", d, err)
			}
			if d, err := c.DiffRange(ctx, p, 1, lg.Tip, "", false); err != nil || d.Label.Kind != "range" {
				t.Fatalf("diff de rango: %+v %v", d, err)
			}
			if info, err := c.Cat(ctx, p, lg.Tip, path); err != nil || info.Kind != "file" || info.Size == 0 {
				t.Fatalf("cat: %+v %v", info, err)
			}
			if b, _, err := c.ReadFile(ctx, p, 0, path, 1<<20); err != nil || len(b) == 0 {
				t.Fatalf("contenido: %q %v", b, err)
			}
			if tr, err := c.Tree(ctx, p, 0, ""); err != nil || len(tr.Entries) == 0 {
				t.Fatalf("tree: %+v %v", tr, err)
			}
			if bl, err := c.Blame(ctx, p, path, 0); err != nil || len(bl.Ranges) == 0 || bl.Ranges[0].Tx == nil {
				t.Fatalf("blame: %+v %v", bl, err)
			}
			fo, err := c.Folders(ctx, p)
			if err != nil || fo.Tip != lg.Tip || fo.Trunk.Tip != lg.Tip {
				t.Fatalf("folders: %+v %v", fo, err)
			}
			if _, err := c.VerifyStatus(ctx, p); err != nil {
				t.Fatalf("verify_status: %v", err)
			}
			if v, err := c.VerifyFull(ctx, p); err != nil || v.Stats.Runs == 0 || v.LastRun == nil {
				t.Fatalf("verify_status completo: %+v %v", v, err)
			}
			rs, err := c.Runs(ctx, p, 1, 0)
			if err != nil || len(rs.Runs) != 1 || rs.Runs[0].RunID == 0 {
				t.Fatalf("runs: %+v %v", rs, err)
			}
			if rs.NextBefore != nil {
				older, err := c.Runs(ctx, p, 1, *rs.NextBefore)
				if err != nil || len(older.Runs) != 1 || older.Runs[0].RunID >= rs.Runs[0].RunID {
					t.Fatalf("runs anteriores: %+v %v", older, err)
				}
			}
			if _, err := c.Board(ctx, p); err != nil {
				t.Fatalf("board: %v", err)
			}
			if q, err := c.Queue(ctx, p); err != nil || len(q.Recent) == 0 {
				t.Fatalf("queue: %+v %v", q, err)
			}
			if _, err := c.Search(ctx, p, "demo", "", 5); err != nil {
				t.Fatalf("search: %v", err)
			}
			if _, err := c.GitCommits(ctx, p, 1, lg.Tip); err != nil {
				t.Fatalf("git_index: %v", err)
			}
			if pol, err := c.ApprovalPolicy(ctx, p); err != nil || len(pol.Zones) != 1 {
				t.Fatalf("approval_policy: %+v %v", pol, err)
			}
			if z, err := c.ZoneFor(ctx, p, "pagos/x.go"); err != nil || len(z.Zones) != 1 {
				t.Fatalf("zone_for: %+v %v", z, err)
			}
			if m, err := c.Markers(ctx, p); err != nil || len(m.Reserved) != 3 {
				t.Fatalf("markers: %+v %v", m, err)
			}
			if _, err := c.Events(ctx, p, 0, 0); err != nil {
				t.Fatalf("events: %v", err)
			}
		})
	}

	// La reversión automática se lee en la ficha, el registro y las pruebas.
	cov, err := c.Tests(ctx, p, 3)
	if err != nil || cov.Position != "reverted" || cov.RevertedBy == nil || *cov.RevertedBy != 4 || cov.FailedIn == nil || cov.FailedIn.OK || cov.CoveredBy == nil || !cov.CoveredBy.OK {
		t.Fatalf("tests del cambio revertido: %+v %v", cov, err)
	}
	if sh, err := c.Show(ctx, p, 4); err != nil || sh.Kind.Type != "revert" || sh.Kind.Of == nil || *sh.Kind.Of != 3 || !sh.ByVerifier() {
		t.Fatalf("show de la reversión: %+v %v", sh, err)
	}

	// Aprobaciones: un cambio en la zona queda retenido y una persona lo aprueba.
	st := folder(jd, p, "", "cobro", "robot")
	jigdtest.Write(t, st.Path, map[string]string{"pagos/x.go": "package pagos\n"})
	var held jigd.Landed
	if err := json.Unmarshal(jd.Call("land", map[string]any{"folder": st.Folder, "agent": "robot", "motive": "cobra"}), &held); err != nil || !held.IsPending() || held.Approval == "" {
		t.Fatalf("land retenido: %+v %v", held, err)
	}
	list, err := c.Approvals(ctx, p)
	if err != nil || len(list) != 1 || list[0].ID != held.Approval {
		t.Fatalf("approvals: %+v %v", list, err)
	}
	if a, err := c.Approval(ctx, p, held.Approval); err != nil || len(a.Reasons) == 0 || a.Reasons[0].Zone != "pagos" {
		t.Fatalf("approval: %+v %v", a, err)
	}
	if _, err := c.Approve(jigd.WithIdentity(ctx, jigd.Identity{Handle: "ana"}), p, held.Approval, "ana"); err != nil {
		t.Fatalf("approve: %v", err)
	}
	if info, err := c.ProjectInfo(ctx, p); err != nil || info.Tip != 5 {
		t.Fatalf("project_info: %+v %v", info, err)
	}
	if _, err := c.ProjectList(ctx); err != nil {
		t.Fatalf("projects: %v", err)
	}
	if _, err := c.ProjectPublic(ctx, p); err != nil {
		t.Fatalf("project_access: %v", err)
	}
	if _, err := c.Derivatives(ctx, p); err != nil {
		t.Fatalf("derivatives: %v", err)
	}
	if _, err := c.GitMirror(ctx, p, false); err != nil {
		t.Fatalf("git_mirror: %v", err)
	}

	// Una reversión pedida por el socket y firmada como «jigd» no se hace pasar por el verificador.
	var manual struct {
		Tx uint64 `json:"tx"`
	}
	if err := json.Unmarshal(jd.Call("revert", map[string]any{"project": p, "tx": 2, "motive": "a mano", "agent": "jigd"}), &manual); err != nil || manual.Tx == 0 {
		t.Fatalf("revert a mano: %+v %v", manual, err)
	}
	if sh, err := c.Show(ctx, p, manual.Tx); err != nil || sh.Agent != "jigd" || sh.Kind.Type != "revert" || sh.ByVerifier() {
		t.Fatalf("show de la reversión a mano: %+v %v", sh, err)
	}
}

// Sin verificación configurada jig da en `trunk` de `folders` solo el nombre del tronco, no la salud.
func TestRealFoldersWithoutVerify(t *testing.T) {
	jd := jigdtest.Start(t)
	p := jd.NewProject(map[string]string{"README.md": "# demo\n"})
	c := jigd.New(jd.Socket)
	ctx := context.Background()
	if err := c.TrunkCreate(ctx, p, jigd.TrunkCreateInput{Name: "v1", Purpose: "versión uno"}); err != nil {
		t.Fatal(err)
	}
	for _, trunk := range []string{"", "v1"} {
		if f, err := c.Folders(jigd.WithTrunk(ctx, trunk), p); err != nil || f.Tip != 1 || f.Trunk.Green != nil {
			t.Fatalf("folders en %q: %+v %v", trunk, f, err)
		}
	}
}

// TestRealTrunksAndMarkers recorre P1 y P2: crear, injertar, cerrar, `tronco@N` y los marcadores de cada tronco.
func TestRealTrunksAndMarkers(t *testing.T) {
	jd := jigdtest.Start(t)
	p := jd.NewProject(map[string]string{"jig.toml": "[trunks]\nmax = 3\nidle_close = \"6m\"\nidle_close_for = [\"v2\"]\n", "a.txt": "a\n"})
	c := jigd.New(jd.Socket)
	ctx := context.Background()
	code := func(err error) string {
		var e *jigd.Error
		if errors.As(err, &e) {
			return e.Code
		}
		return ""
	}

	list, err := c.Trunks(ctx, p)
	if err != nil || len(list.Trunks) != 1 || list.Trunks[0].Name != jigd.Principal || list.Open != 1 || list.Max != 3 || list.Trunks[0].IsClosed() {
		t.Fatalf("trunks: %+v %v", list, err)
	}
	if err := c.TrunkCreate(ctx, p, jigd.TrunkCreateInput{Name: "v1", Purpose: "versión uno", Origin: "principal@1", By: "ana"}); err != nil {
		t.Fatal(err)
	}
	if err := c.TrunkCreate(ctx, p, jigd.TrunkCreateInput{Name: "v1", Purpose: "otra vez"}); code(err) != "Conflict" {
		t.Fatalf("repetido: %v", err)
	}
	if err := c.TrunkCreate(ctx, p, jigd.TrunkCreateInput{Name: "v2", Purpose: "dos"}); err != nil {
		t.Fatal(err)
	}
	if err := c.TrunkCreate(ctx, p, jigd.TrunkCreateInput{Name: "v3", Purpose: "tres"}); !jigd.IsTrunkLimit(err) {
		t.Fatalf("cupo: %v", err)
	}
	jd.Land(p, "v1", "uno en v1", map[string]string{"b.txt": "b\n"})
	jd.Land(p, "v1", "dos en v1", map[string]string{"c.txt": "c\n"})
	list, err = c.Trunks(ctx, p)
	v1, _ := list.Find("v1")
	if err != nil || v1.PendingCount() != 2 || v1.PendingGraft.To != jigd.Principal || v1.PendingGraft.Ranges[0] != (jigd.GraftRange{From: 2, To: 3}) {
		t.Fatalf("pendiente: %+v %v", v1.PendingGraft, err)
	}
	// `v1` no está en `idle_close_for`: nunca se cierra solo. `v2` sí: plazo y fecha, que se apaga mientras una carpeta trabaja.
	v2, _ := list.Find("v2")
	if v1.IdleCloseMs != nil || v1.ClosesAtMs != nil || v2.IdleCloseMs == nil || *v2.IdleCloseMs != 360000 || v2.ClosesAtMs == nil || *v2.ClosesAtMs != v2.LastLandMs+360000 {
		t.Fatalf("cierre por inactividad: v1 %+v v2 %+v", v1, v2)
	}
	busy := folder(jd, p, "v2", "ocupada", "ana")
	list, err = c.Trunks(ctx, p)
	if v2, _ = list.Find("v2"); err != nil || v2.BusyFolders != 1 || v2.IdleCloseMs == nil || v2.ClosesAtMs != nil {
		t.Fatalf("v2 con una carpeta: %+v %v", v2, err)
	}
	jd.Call("release", map[string]any{"folder": busy.Folder})
	if v1.Origin == nil || v1.Origin.Trunk != jigd.Principal || v1.Origin.Tx != 1 || v1.Tip != 3 || v1.CreatedBy == "" || v1.CreatedMs == 0 || v1.LastLandMs == 0 {
		t.Fatalf("fila de v1: %+v", v1)
	}

	// Referencias tronco@N en las dos direcciones.
	if sh, err := c.Show(jigd.WithTrunk(ctx, "v1"), p, 2); err != nil || sh.Motive != "uno en v1" {
		t.Fatalf("show v1@2: %+v %v", sh, err)
	}
	if d, err := c.DiffAll(ctx, p, "principal@1..v1@3"); err != nil || len(d.Files) != 2 {
		t.Fatalf("diff entre troncos: %+v %v", d, err)
	}

	// Injertos: con autoría delegada, y la ficha de los dos lados.
	st := folder(jd, p, "", "injertar", "ana")
	var g jigd.Grafted
	raw := jd.Call("graft", map[string]any{"folder": st.Folder, "agent": "ana", "source": "v1@2..v1@3", "motive": "lleva v1", "squash": true, "author": "Ana <ana@x>"})
	if err := json.Unmarshal(raw, &g); err != nil || !g.Landed || g.Tx != 2 {
		t.Fatalf("graft: %+v %v", g, err)
	}
	jd.Call("release", map[string]any{"folder": st.Folder, "agent": "ana"})
	into, err := c.Show(ctx, p, 2)
	gf := into.ServerSaw.GraftedFrom
	if err != nil || gf == nil || gf.Trunk != "v1" || gf.From != 2 || gf.To != 3 || !gf.Squash || into.MergedBy == nil {
		t.Fatalf("show del injerto: %+v %v", into.ServerSaw, err)
	}
	from, err := c.Show(jigd.WithTrunk(ctx, "v1"), p, 3)
	gt := from.ServerSaw.GraftedTo
	if err != nil || len(gt) != 1 || gt[0].Trunk != jigd.Principal || gt[0].Tx != 2 || !gt[0].Squash {
		t.Fatalf("show del origen: %+v %v", gt, err)
	}
	list, err = c.Trunks(ctx, p)
	v1, _ = list.Find("v1")
	if err != nil || v1.PendingCount() != 0 || len(v1.GraftedChanges) != 1 || v1.GraftedChanges[0].Trunk != jigd.Principal || v1.GraftedChanges[0].Tx != 2 || v1.GraftedChanges[0].From != 2 || v1.GraftedChanges[0].To != 3 {
		t.Fatalf("injertos de v1: %+v %v", v1.GraftedChanges, err)
	}

	// Marcadores, cada tronco los suyos.
	inV1 := jigd.WithTrunk(ctx, "v1")
	for _, m := range []struct {
		ctx        context.Context
		name, kind string
		tx         uint64
	}{{ctx, "v1.0", "fixed", 2}, {ctx, "produccion", "moving", 1}, {inV1, "rc1", "fixed", 3}} {
		if err := c.MarkCreate(m.ctx, p, m.name, m.kind, m.tx, "prueba", "ana"); err != nil {
			t.Fatalf("mark_create %s: %v", m.name, err)
		}
	}
	if err := c.MarkCreate(ctx, p, "v1.0", "fixed", 1, "otra", "ana"); code(err) != "Conflict" {
		t.Fatalf("un fijo no se recrea: %v", err)
	}
	if err := c.MarkMove(ctx, p, "v1.0", 1, "no", "ana"); code(err) != "Conflict" {
		t.Fatalf("un fijo no se mueve: %v", err)
	}
	if err := c.MarkMove(ctx, p, "produccion", 2, "sube", "ana"); err != nil {
		t.Fatal(err)
	}
	// la historia dice el último movimiento, que `markers` sin nombre no trae
	if h, err := c.MarkHistory(ctx, p, "produccion"); err != nil || len(h) != 2 || h[1].Op != "move" || h[1].From != 1 || h[1].Tx != 2 || h[1].Reason != "sube" || h[1].By != "ana" || h[1].TimeMs == 0 {
		t.Fatalf("historia del móvil: %+v %v", h, err)
	}
	ms, err := c.Markers(ctx, p)
	if err != nil || len(ms.Markers) != 2 || ms.Markers[0].Name != "produccion" || ms.Markers[0].Kind != "moving" || ms.Markers[0].Tx != 2 || ms.Markers[0].CreatedMs == 0 || ms.Markers[0].CreatedBy != "ana" {
		t.Fatalf("markers de principal: %+v %v", ms, err)
	}
	if ms, err = c.Markers(inV1, p); err != nil || len(ms.Markers) != 1 || ms.Markers[0].Name != "rc1" || ms.Tip != 3 {
		t.Fatalf("markers de v1: %+v %v", ms, err)
	}
	if err := c.MarkDelete(ctx, p, "produccion", "fin", "ana"); err != nil {
		t.Fatal(err)
	}
	if ms, _ = c.Markers(ctx, p); len(ms.Markers) != 1 || len(ms.Deleted) != 1 {
		t.Fatalf("borrado: %+v", ms)
	}

	// Cerrar: solo lectura y no se reabre.
	if err := c.TrunkClose(ctx, p, jigd.TrunkCloseInput{Name: "v1", GraftedTo: jigd.Principal, By: "ana"}); err != nil {
		t.Fatal(err)
	}
	if _, err := jd.Request("start", map[string]any{"project": p, "trunk": "v1", "task": "tarde", "agent": "ana"}); err == nil || !strings.Contains(err.Error(), "Closed") {
		t.Fatalf("start en un tronco cerrado: %v", err)
	}
	if _, err := c.Log(inV1, p, 0, 0, 5); err != nil {
		t.Fatalf("las lecturas siguen: %v", err)
	}
	list, err = c.Trunks(ctx, p)
	if v1, _ = list.Find("v1"); err != nil || !v1.IsClosed() || v1.GraftedTo != jigd.Principal || v1.ClosedReason != "grafted" || v1.ClosedMs == 0 || list.Open != 2 {
		t.Fatalf("cerrado: %+v %d %v", v1, list.Open, err)
	}
	if err := c.TrunkClose(ctx, p, jigd.TrunkCloseInput{Name: jigd.Principal}); err == nil {
		t.Fatal("principal no se cierra")
	}
}

// folder abre una carpeta de trabajo como un agente, por el protocolo: prepara lo que las pruebas de lectura necesitan ver.
func folder(jd *jigdtest.Server, project, trunk, task, agent string) (st struct {
	Folder string `json:"folder"`
	Path   string `json:"path"`
}) {
	args := map[string]any{"project": project, "task": task, "agent": agent}
	if trunk != "" {
		args["trunk"] = trunk
	}
	_ = json.Unmarshal(jd.Call("start", args), &st)
	return st
}

// TestRealEntrar pasa `land` con los archivos dentro (también uno que sube por `blob_put`), el ensayo de `graft` y `graft` por un
// jigd real. Pide P16: con uno anterior se salta.
func TestRealEntrar(t *testing.T) {
	jd := jigdtest.Start(t)
	p := jd.NewProject(map[string]string{"a.txt": "uno\n"})
	c := jigd.New(jd.Socket)
	ctx := context.Background()
	file := func(path, content string) jigd.LandFile { return jigd.LandFile{Path: path, Content: []byte(content)} }
	land := func(trunk string, base uint64, files ...jigd.LandFile) (jigd.Landed, error) {
		return c.Land(ctx, jigd.LandInput{Project: p, Trunk: trunk, Base: base, Files: files, Motive: "cambio", Task: "prueba", Agent: "ana"})
	}

	// `blob_put` nombra cada contenido por su hash, que es el que ya da `cat` (BLAKE3).
	sum := blake3.Sum256([]byte("uno\n"))
	if _, info, err := c.ReadFile(ctx, p, 1, "a.txt", 0); err != nil || info.Hash != hex.EncodeToString(sum[:]) {
		t.Fatalf("hash de cat: %q %v", info.Hash, err)
	}
	got, err := land("", 1, file("chico.txt", "c\n"))
	var je *jigd.Error
	if errors.As(err, &je) && je.Code == jigd.CodeOutdated {
		t.Skip("este jigd todavía no entra cambios sin carpeta de trabajo (P16): " + err.Error())
	}
	if err != nil || !got.Landed || got.Tx != 2 {
		t.Fatalf("land: %+v %v", got, err)
	}
	big := strings.Repeat("0123456789abcdef", 1<<18) // 4 MiB: no cabe en la petición
	got, err = land("", 2, file("grande.txt", big))
	if errors.As(err, &je) && strings.Contains(string(je.Details), "too_large") {
		t.Log("este jigd todavía no recibe contenido grande (blob_put): ", err)
		big = "grande\n"
		got, err = land("", 2, file("grande.txt", big))
	}
	if err != nil || got.Tx != 3 {
		t.Fatalf("land grande: %+v %v", got, err)
	}
	if b, _, err := c.ReadFile(ctx, p, 3, "grande.txt", 0); err != nil || string(b) != big {
		t.Fatalf("el contenido subido no es el enviado: %d bytes, %v", len(b), err)
	}
	if err := c.TrunkCreate(ctx, p, jigd.TrunkCreateInput{Name: "v1", Purpose: "versión uno", Origin: "principal@3"}); err != nil {
		t.Fatal(err)
	}
	if got, err = land("v1", 1, file("a.txt", "dos\n")); err != nil || !got.Landed { // en v1, la base es un @N de v1
		t.Fatalf("land en v1: %+v %v", got, err)
	}
	graft := jigd.GraftInput{Project: p, Source: "v1@" + fmt.Sprint(got.Tx), Motive: "lleva v1", Agent: "ana", Squash: true}
	if r, err := c.GraftRehearsal(ctx, graft); err != nil || !r.Clean {
		t.Fatalf("ensayo limpio: %+v %v", r, err)
	}
	if _, err := land("", 3, file("a.txt", "tres\n")); err != nil {
		t.Fatal(err)
	}
	r, err := c.GraftRehearsal(ctx, graft)
	if err != nil || r.Clean || len(r.Conflicts) != 1 || r.Conflicts[0].Path != "a.txt" || r.Conflicts[0].MineHash == "" || r.Conflicts[0].TheirsHash == "" {
		t.Fatalf("ensayo con choque: %+v %v", r, err)
	}
	_, err = c.Graft(ctx, graft)
	if d, ok := jigd.ConflictOf(err); !ok || d.Conflicts[0].Path != "a.txt" {
		t.Fatalf("graft con choque: %+v %v", d, err)
	}
	if allowed, err := c.ActAsAllowed(ctx, p); err != nil {
		t.Fatalf("act_as: %v %v", allowed, err)
	}
}
