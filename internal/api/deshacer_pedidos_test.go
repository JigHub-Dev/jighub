package api_test

// Deshacer un pedido entero contra un jigd de verdad (JIGHUB_E2E_JIGD o ~/.jig/bin/jigd).

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/index"
	"jighub/internal/issues"
	"jighub/internal/jigd"
	"jighub/internal/jigdtest"
	"jighub/internal/labels"
	"jighub/internal/revert"
)

type undoEnv struct {
	*fixture
	jd  *jigdtest.Server
	cp  conv.Project
	tok string
}

const undoURL = "/api/v1/projects/acme/cerrado/undos"

func setupUndo(t *testing.T) *undoEnv {
	t.Helper()
	jd := jigdtest.Start(t)
	f := setup(t)
	f.withIssues()
	f.a.SetTools(api.Tools{JD: jigd.New(jd.Socket)})
	jd.Create("cerrado", map[string]string{"a.txt": "uno\ndos\ntres\ncuatro\ncinco\nseis\nsiete\n", "o.txt": "o\n"})
	e := &undoEnv{fixture: f, jd: jd, cp: conv.Project{ID: f.priv.ID, OrgID: f.org.ID, OrgSlug: "acme", Slug: "cerrado"}}
	e.tok = f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectLand, authz.ProjectComment)
	return e
}

func (e *undoEnv) issues() *issues.Service {
	c := conv.New(e.pool, e.q)
	return issues.New(e.pool, e.q, c, labels.New(e.q, c))
}

// issue abre un issue; con parent lo cuelga de él.
func (e *undoEnv) issue(t *testing.T, title string, parent int) int {
	t.Helper()
	body := fmt.Sprintf(`{"title":%q}`, title)
	if parent > 0 {
		body = fmt.Sprintf(`{"title":%q,"parent":%d}`, title, parent)
	}
	code, o, _ := e.send("POST", "/api/v1/projects/acme/cerrado/issues", e.tok, body)
	if code != 201 {
		t.Fatalf("abrir issue: %d %v", code, o)
	}
	return int(o["number"].(float64))
}

func (e *undoEnv) read(t *testing.T, path string) string {
	t.Helper()
	data, _, err := jigd.New(e.jd.Socket).ReadFile(context.Background(), "cerrado", 0, path, 1<<20)
	if err != nil {
		return "(no está)"
	}
	return string(data)
}

func (e *undoEnv) tip(t *testing.T) uint64 {
	t.Helper()
	log, err := jigd.New(e.jd.Socket).Log(context.Background(), "cerrado", 0, 0, 1)
	if err != nil {
		t.Fatal(err)
	}
	return log.Tip
}

func (e *undoEnv) post(t *testing.T, url, body string) (int, map[string]any) {
	t.Helper()
	code, o, _ := e.send("POST", url, e.tok, body)
	return code, o
}

// undo ensaya y confirma.
func (e *undoEnv) undo(t *testing.T, url, source string) (int, map[string]any) {
	t.Helper()
	code, o := e.post(t, url, `{`+source+`"dry_run":true}`)
	if code != 200 {
		t.Fatalf("ensayo: %d %v", code, o)
	}
	return e.post(t, url, fmt.Sprintf(`{%s"motive":"fuera","seen":%q}`, source, o["seen"]))
}

func txs(list any) []uint64 {
	var out []uint64
	items, _ := list.([]any)
	for _, x := range items {
		out = append(out, uint64(x.(map[string]any)["tx"].(float64)))
	}
	return out
}

const original = "uno\ndos\ntres\ncuatro\ncinco\nseis\nsiete\n"

// Un pedido con un sub-issue: se deshace entero conservando lo de otros, se rehace y se vuelve a deshacer.
func TestUndoRequest(t *testing.T) {
	e := setupUndo(t)
	parent := e.issue(t, "Pedido", 0)
	child := e.issue(t, "Parte", parent)
	l1 := e.jd.Land("cerrado", "", "fixes #"+strconv.Itoa(parent), map[string]string{"a.txt": "UNO\ndos\ntres\ncuatro\ncinco\nseis\nsiete\n"})
	e.jd.Land("cerrado", "", "otra cosa", map[string]string{"o.txt": "o2\n"})
	// Es del pedido por su tarea de jig; el de abajo solo lo menciona y no lo es.
	var landed struct {
		Tx uint64 `json:"tx"`
	}
	if err := json.Unmarshal(e.jd.Call("land", map[string]any{"project": "cerrado", "files": []any{map[string]any{"path": "b.txt", "content": "b\n"}}, "motive": "la parte", "task": "#" + strconv.Itoa(child) + " parte", "agent": "luis"}), &landed); err != nil {
		t.Fatal(err)
	}
	l3 := landed.Tx
	e.jd.Call("land", map[string]any{"project": "cerrado", "files": []any{map[string]any{"path": "m.txt", "content": "m\n"}}, "motive": "visto al hacer #" + strconv.Itoa(parent), "task": "otra", "agent": "luis"})
	l4 := e.jd.Land("cerrado", "", "arreglo de otro", map[string]string{"a.txt": "UNO\ndos\ntres\ncuatro\ncinco\nseis\nSIETE\n"})
	l5 := e.jd.Land("cerrado", "", "fixes #"+strconv.Itoa(child), map[string]string{"c.txt": "c\n"})
	source := fmt.Sprintf(`"issue":%d,`, parent)
	// Con los enlaces ya leídos por jighub (los demás tests los leen de jig).
	refreshIndex(t, e)
	if err := e.issues().Reconcile(context.Background(), e.priv, e.cp, issues.Verde{Pruebas: jigd.PruebasNadie, Tip: e.tip(t)}); err != nil {
		t.Fatal(err)
	}

	reader := e.token(t, e.ana, e.ana, authz.ProjectRead)
	if code, o, _ := e.send("POST", undoURL, reader, `{`+source+`"dry_run":true}`); code != 403 {
		t.Fatalf("sin project.land: %d %v", code, o)
	}
	code, o := e.post(t, undoURL, `{`+source+`"dry_run":true}`)
	if code != 200 || !slices.Equal(txs(o["changes"]), []uint64{l5, l3, l1}) || !slices.Equal(txs(o["others"]), []uint64{l4}) || o["files"] != float64(3) || o["blocker"] != nil {
		t.Fatalf("ensayo: %d %v", code, o)
	}
	why := o["why"].(map[string]any)
	if why[fmt.Sprint(l1)] != "fixes" || why[fmt.Sprint(l3)] != "task" {
		t.Fatalf("por qué: %v", why)
	}
	tip := e.tip(t)
	if code, o := e.post(t, undoURL, `{`+source+`"motive":"fuera"}`); code != 422 {
		t.Fatalf("sin seen: %d %v", code, o)
	}
	if code, o := e.post(t, undoURL, `{`+source+`"motive":"fuera","seen":"otra"}`); code != 409 || errCode(o) != "preview_changed" || e.tip(t) != tip {
		t.Fatalf("vista vieja: %d %v", code, o)
	}
	code, o = e.undo(t, undoURL, source)
	if code != 200 || o["state"] != "done" || o["undone"] != float64(3) || o["left"] != float64(0) {
		t.Fatalf("deshacer: %d %v", code, o)
	}
	if got := e.read(t, "a.txt"); got != "uno\ndos\ntres\ncuatro\ncinco\nseis\nSIETE\n" || e.read(t, "b.txt") != "(no está)" || e.read(t, "c.txt") != "(no está)" || e.read(t, "o.txt") != "o2\n" {
		t.Fatalf("tronco: %q %q %q", got, e.read(t, "b.txt"), e.read(t, "c.txt"))
	}
	id := o["id"].(string)
	if code, o, _ := e.send("GET", undoURL+"/"+id, e.tok, ""); code != 200 || o["state"] != "done" || len(o["steps"].([]any)) != 3 {
		t.Fatalf("estado: %d %v", code, o)
	}
	if code, o := e.post(t, undoURL, `{`+source+`"dry_run":true}`); code != 200 || o["left"] != float64(0) || o["blocker"] == nil {
		t.Fatalf("ya deshecho: %d %v", code, o)
	}
	code, o = e.undo(t, undoURL+"/"+id+"/redo", "")
	if code != 200 || o["state"] != "done" || e.read(t, "b.txt") != "b\n" || e.read(t, "c.txt") != "c\n" || !strings.HasPrefix(e.read(t, "a.txt"), "UNO\n") {
		t.Fatalf("rehacer: %d %v", code, o)
	}
	code, o = e.undo(t, undoURL, source)
	if code != 200 || o["state"] != "done" || o["total"] != float64(3) || e.read(t, "b.txt") != "(no está)" || !strings.HasSuffix(e.read(t, "a.txt"), "SIETE\n") {
		t.Fatalf("deshacer otra vez: %d %v", code, o)
	}
}

// Si algo de otro choca, no se escribe nada; dejándolo fuera a propósito, el resto sale entero.
func TestUndoRequestClash(t *testing.T) {
	e := setupUndo(t)
	n := e.issue(t, "Pedido", 0)
	fixes := "fixes #" + strconv.Itoa(n)
	l1 := e.jd.Land("cerrado", "", fixes, map[string]string{"b.txt": "b\n"})
	l2 := e.jd.Land("cerrado", "", fixes, map[string]string{"a.txt": "UNO\ndos\ntres\ncuatro\ncinco\nseis\nsiete\n"})
	e.jd.Land("cerrado", "", "otro toca la misma línea", map[string]string{"a.txt": "Uno!\ndos\ntres\ncuatro\ncinco\nseis\nsiete\n"})
	source := fmt.Sprintf(`"issue":%d,`, n)
	tip := e.tip(t)
	code, o := e.undo(t, undoURL, source)
	if code != 409 || errCode(o) != "batch_blocked" || e.tip(t) != tip {
		t.Fatalf("choque: %d %v", code, o)
	}
	code, o = e.undo(t, undoURL, source+fmt.Sprintf(`"omit":[%d],`, l2))
	if code != 200 || o["state"] != "done" || o["total"] != float64(1) || e.read(t, "b.txt") != "(no está)" {
		t.Fatalf("sin el que choca (@%d): %d %v", l1, code, o)
	}
}

// Una tarea de jig; y dos personas a la vez: entra una vez y nada se revierte dos veces.
func TestUndoRequestTaskAndTwoAtOnce(t *testing.T) {
	e := setupUndo(t)
	for i := range 6 {
		e.jd.Call("land", map[string]any{"project": "cerrado", "files": []any{map[string]any{"path": fmt.Sprintf("t%d.txt", i), "content": "x\n"}}, "motive": "m", "task": "la tarea", "agent": "luis"})
	}
	code, o := e.post(t, undoURL, `{"task":"la tarea","dry_run":true}`)
	if code != 200 || o["total"] != float64(6) {
		t.Fatalf("ensayo: %d %v", code, o)
	}
	body := fmt.Sprintf(`{"task":"la tarea","motive":"fuera","seen":%q}`, o["seen"])
	tip := e.tip(t)
	type answer struct {
		code int
		o    map[string]any
	}
	got := make(chan answer)
	for range 2 {
		go func() {
			code, o, _ := e.send("POST", undoURL, e.tok, body)
			got <- answer{code, o}
		}()
	}
	a, b := <-got, <-got
	if e.tip(t) != tip+6 {
		t.Fatalf("punta %d, se esperaba %d: %v %v", e.tip(t), tip+6, a, b)
	}
	done := 0
	for _, x := range []answer{a, b} {
		switch {
		case x.code == 200 && x.o["state"] == "done":
			done++
		case x.code == 409 && (errCode(x.o) == "undo_running" || errCode(x.o) == "preview_changed"):
		case x.code == 200 && x.o["state"] == "stopped": // llegó cuando el otro ya había soltado parte
		default:
			t.Fatalf("respuesta: %d %v", x.code, x.o)
		}
	}
	if done < 1 {
		t.Fatalf("nadie lo terminó: %v %v", a, b)
	}
}

// El servidor se corta entre que jig entra una reversión y se apunta: se ve parado, se sigue y rehacer la incluye.
func TestUndoRequestInterrupted(t *testing.T) {
	e := setupUndo(t)
	ctx := context.Background()
	for i := range 4 {
		e.jd.Call("land", map[string]any{"project": "cerrado", "files": []any{map[string]any{"path": fmt.Sprintf("t%d.txt", i), "content": "x\n"}}, "motive": "m", "task": "corte", "agent": "luis"})
	}
	svc := revert.Service{JD: jigd.New(e.jd.Socket), Q: e.q}
	src := revert.Source{Kind: revert.SourceTask, Ref: "corte"}
	v, err := svc.Survey(ctx, e.priv, e.ana, src, nil)
	if err != nil {
		t.Fatal(err)
	}
	var first uint64
	func() {
		defer func() { _ = recover() }()
		_, _ = svc.Run(ctx, e.priv, e.ana, v, revert.RunInput{Confirm: true, Seen: v.Seen(), Motive: "fuera",
			Done: func(s revert.Step) { first = s.Tx; panic("corte") }})
	}()
	if first == 0 {
		t.Fatal("no llegó a revertir ninguno")
	}
	if _, err := e.pool.Exec(ctx, "UPDATE request_undo_steps SET state = 'trying', new_tx = 0 WHERE tx = $1", int64(first)); err != nil {
		t.Fatal(err)
	}
	code, o, _ := e.send("GET", undoURL, e.tok, "")
	list := o["undos"].([]any)
	id := list[0].(map[string]any)["id"].(string)
	if code != 200 || list[0].(map[string]any)["state"] != "running" {
		t.Fatalf("con el plazo vivo: %d %v", code, o)
	}
	if code, o := e.post(t, undoURL+"/"+id+"/continue", `{}`); code != 409 || errCode(o) != "undo_running" {
		t.Fatalf("seguir con el plazo vivo: %d %v", code, o)
	}
	if _, err := e.pool.Exec(ctx, "UPDATE request_undos SET lease_until = $1", time.Now().Add(-time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, o, _ := e.send("GET", undoURL+"/"+id, e.tok, ""); o["state"] != "stopped" || o["left"] == float64(0) || o["stopped"] == nil {
		t.Fatalf("parado: %v", o)
	}
	code, o = e.post(t, undoURL+"/"+id+"/continue", `{}`)
	if code != 200 || o["state"] != "done" || o["undone"] != float64(4) {
		t.Fatalf("seguir: %d %v", code, o)
	}
	for _, s := range o["steps"].([]any) {
		if s.(map[string]any)["new_tx"] == nil {
			t.Fatalf("uno quedó sin apuntar y rehacer no lo devolvería: %v", o["steps"])
		}
	}
	code, o = e.undo(t, undoURL+"/"+id+"/redo", "")
	if code != 200 || o["state"] != "done" || o["total"] != float64(4) || e.read(t, "t0.txt") != "x\n" || e.read(t, "t3.txt") != "x\n" {
		t.Fatalf("rehacer: %d %v", code, o)
	}
}

// Mientras se deshace entran cambios: uno del pedido impide decir «hecho» y pide volver a confirmar; uno ajeno que choca lo para
// diciendo dónde.
func TestUndoRequestMeanwhile(t *testing.T) {
	e := setupUndo(t)
	ctx := context.Background()
	n := e.issue(t, "Pedido", 0)
	fixes := "fixes #" + strconv.Itoa(n)
	e.jd.Land("cerrado", "", fixes, map[string]string{"a.txt": "UNO\ndos\ntres\ncuatro\ncinco\nseis\nsiete\n"})
	e.jd.Land("cerrado", "", fixes, map[string]string{"b.txt": "b\n"})
	svc := revert.Service{JD: jigd.New(e.jd.Socket), Q: e.q}
	src := revert.Source{Kind: revert.SourceIssue, Ref: strconv.Itoa(n), Issues: e.issues(), Project: e.cp}
	v, err := svc.Survey(ctx, e.priv, e.ana, src, nil)
	if err != nil {
		t.Fatal(err)
	}
	ran, err := svc.Run(ctx, e.priv, e.ana, v, revert.RunInput{Confirm: true, Seen: v.Seen(), Motive: "fuera", Done: func(s revert.Step) {
		if s.Tx == v.Batch.Steps[0].Tx {
			e.jd.Land("cerrado", "", "otro, en la misma línea", map[string]string{"a.txt": "Uno!\ndos\ntres\ncuatro\ncinco\nseis\nsiete\n"})
		}
	}})
	if err != nil || ran.Undo.State(time.Now()) != revert.UndoStopped || ran.Undo.Row.StoppedTx == 0 || !strings.Contains(ran.Undo.Row.StoppedWhy, "a.txt") {
		t.Fatalf("choque a mitad: %v %+v", err, ran.Undo.Row)
	}
	id := ran.Undo.Row.ID.String()
	if code, o := e.post(t, undoURL+"/"+id+"/continue", `{}`); code != 409 || errCode(o) != "preview_changed" {
		t.Fatalf("seguir sin mirar: %d %v", code, o)
	}
	e.jd.Land("cerrado", "", "se quita el cambio ajeno", map[string]string{"a.txt": "UNO\ndos\ntres\ncuatro\ncinco\nseis\nsiete\n"})
	v, err = svc.Survey(ctx, e.priv, e.ana, src, nil)
	if err != nil {
		t.Fatal(err)
	}
	ran, err = svc.Run(ctx, e.priv, e.ana, v, revert.RunInput{Confirm: true, Seen: v.Seen(), Motive: "fuera", Done: func(revert.Step) {
		e.jd.Land("cerrado", "", fixes, map[string]string{"d.txt": "tarde\n"})
	}})
	if err != nil || ran.Undo.State(time.Now()) != revert.UndoStopped || !strings.Contains(ran.Undo.Row.StoppedWhy, "nuevos del pedido") {
		t.Fatalf("cambio nuevo del pedido: %v %+v", err, ran.Undo.Row)
	}
	code, o := e.undo(t, undoURL, fmt.Sprintf(`"issue":%d,`, n))
	if code != 200 || o["state"] != "done" || o["id"] != id || e.read(t, "d.txt") != "(no está)" || e.read(t, "a.txt") != original {
		t.Fatalf("terminar: %d %v %q", code, o, e.read(t, "a.txt"))
	}
}

// Tiempos con 5, 50 y 200 cambios (JIGHUB_MEDIR=1).
func TestUndoRequestTimes(t *testing.T) {
	if os.Getenv("JIGHUB_MEDIR") == "" {
		t.Skip("solo con JIGHUB_MEDIR=1")
	}
	for _, n := range []int{5, 50, 200} {
		t.Run(strconv.Itoa(n), func(t *testing.T) {
			e := setupUndo(t)
			for i := range n {
				e.jd.Call("land", map[string]any{"project": "cerrado", "files": []any{map[string]any{"path": fmt.Sprintf("m/%d.txt", i), "content": "x\n"}}, "motive": "m", "task": "medir", "agent": "luis"})
			}
			refreshIndex(t, e) // como en el servidor, con el índice al día
			start := time.Now()
			code, o := e.post(t, undoURL, `{"task":"medir","dry_run":true}`)
			if code != 200 {
				t.Fatalf("ensayo: %d %v", code, o)
			}
			preview := time.Since(start)
			raw, _ := json.Marshal(o)
			start = time.Now()
			code, o = e.post(t, undoURL, fmt.Sprintf(`{"task":"medir","motive":"fuera","seen":%q}`, o["seen"]))
			calls := 1
			for code == 200 && o["retry"] == true {
				code, o = e.post(t, undoURL+"/"+o["id"].(string)+"/continue", `{}`)
				calls++
			}
			if code != 200 || o["state"] != "done" {
				t.Fatalf("deshacer: %d %v", code, o)
			}
			t.Logf("%d cambios: ensayo %s (%d KiB), deshacer %s en %d llamada(s)", n, preview.Round(time.Millisecond), len(raw)/1024, time.Since(start).Round(time.Millisecond), calls)
		})
	}
}

func refreshIndex(t *testing.T, e *undoEnv) {
	t.Helper()
	if _, _, err := index.Refresh(context.Background(), e.q, jigd.New(e.jd.Socket), e.priv); err != nil {
		t.Fatal(err)
	}
}
