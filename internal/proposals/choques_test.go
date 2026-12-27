package proposals_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"jighub/internal/jigd"
	"jighub/internal/proposals"
)

const lineas = "a\nb\nc\nd\ne\nf\ng\n"

// conLineas pone en principal un archivo de varias líneas, para que un cambio de principal en otra línea encaje según jighub y solo
// jig (que en este doble une por archivo entero) vea el choque.
func conLineas(e *trunkEnv, f string) {
	e.tj.seed("app", map[string]string{"README.md": "# app\n", "main.go": "package main\n", "lib/util.go": "package lib\n", "f.txt": f})
}

// El choque de jig se dice archivo por archivo, con el porqué, los @N y qué hacer: al ensayar y al unir. No se guarda nada.
func TestGraftConflictIsExplainedPerFile(t *testing.T) {
	e := newTrunkEnv(t)
	conLineas(e, lineas)
	pr := e.propose("Cambia la b", proposals.FileInput{Path: "f.txt", Content: []byte("a\nB\nc\nd\ne\nf\ng\n")})
	conLineas(e, "a\nb\nc\nd\ne\nF\ng\n")

	c := e.check(pr, "aplica")
	if c.State != "fail" || !strings.Contains(c.Detail, "al ensayar la unión") || !strings.Contains(c.Detail, proposals.NextStep) || len(c.Clashes) != 1 {
		t.Fatalf("aplica: %+v", c)
	}
	if got := c.Clashes[0]; got.Path != "f.txt" || got.Why != "la propuesta y principal lo cambiaron a la vez y jig no puede combinarlo" || got.ChangedIn() != "@9" {
		t.Fatalf("choque: %+v", got)
	}
	// El ensayo se guarda: mirar otra vez no vuelve a preguntar y conserva los archivos.
	if c = e.check(pr, "aplica"); len(c.Clashes) != 1 || c.Clashes[0].Path != "f.txt" || len(e.tj.rehearsals) != 1 {
		t.Fatalf("segunda mirada: %+v (%d ensayos)", c, len(e.tj.rehearsals))
	}
	if r := e.tj.rehearsals[0]; r.Source != "propuesta/1@2..propuesta/1@2" || !r.Squash || r.Trunk != "" || r.Project != "app" {
		t.Fatalf("ensayo: %+v", r)
	}

	tip := e.tj.tips["app"]
	_, err := e.svc.Merge(e.ctx, e.p, "/equipo/app", e.carmen, pr.Number, revOf(e.ctx, e.svc, e.p, pr.Number))
	var need *proposals.ErrNeedsUpdate
	if !errors.As(err, &need) || need.At != "propuesta/1@2" || need.Tip != tip || len(need.Clashes) != 1 || need.Clashes[0].Path != "f.txt" {
		t.Fatalf("unir: %v %+v", err, need)
	}
	for _, want := range []string{"f.txt", "No se guardó nada", "Subir una versión"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("el mensaje no dice %q: %v", want, err)
		}
	}
	got, _ := e.svc.Get(e.ctx, e.p, pr.Number)
	if e.tj.tips["app"] != tip || got.State != "open" || e.tj.trunks["propuesta/1"].closed {
		t.Fatalf("nada debía cambiar: @%d %+v", e.tj.tips["app"], got)
	}
}

// Sin tronco corto, el choque lo da el `land` en principal, con la misma forma.
func TestDirectMergeConflictIsExplained(t *testing.T) {
	e := newTrunkEnv(t)
	e.tj.denyCreate = &jigd.Error{Op: "trunk_create", Code: "TrunkLimit", Message: "hay 8 troncos abiertos"}
	conLineas(e, lineas)
	pr := e.propose("Cambia la b", proposals.FileInput{Path: "f.txt", Content: []byte("a\nB\nc\nd\ne\nf\ng\n")})
	base := e.tj.tips["app"]
	e.tj.beforeLand = func() { conLineas(e, "a\nX\nc\nd\ne\nf\ng\n") }

	_, err := e.svc.Merge(e.ctx, e.p, "/equipo/app", e.carmen, pr.Number, revOf(e.ctx, e.svc, e.p, pr.Number))
	var need *proposals.ErrNeedsUpdate
	if !errors.As(err, &need) || len(need.Clashes) != 1 || need.Clashes[0].Path != "f.txt" || need.At != "" {
		t.Fatalf("unir: %v %+v", err, need)
	}
	if in := e.tj.lands[len(e.tj.lands)-1]; in.Base != base || in.Trunk != "" || in.Author != "ana" || len(in.Files) != 1 || in.Task == "" {
		t.Fatalf("land: %+v", in)
	}
	if e.tj.trees["app"][e.tj.tips["app"]]["f.txt"] != "a\nX\nc\nd\ne\nf\ng\n" {
		t.Fatal("principal no debía cambiar")
	}
}

// Cuando jig explica el choque, se dice lo suyo y no lo que parece por las huellas; la orden para una carpeta no se enseña.
func TestAClashSaysWhatJigExplains(t *testing.T) {
	e := newTrunkEnv(t)
	pr := e.propose("Guía", proposals.FileInput{Path: "docs/a.md", Content: []byte("a\n")})
	for want, extra := range map[string]string{
		"a.md: tú lo renombraste a b.md y @12 a c.md.":  `"rule":"file","note":"a.md: tú lo renombraste a b.md y @12 a c.md.\njig resolve b.md --theirs se queda con c.md; --mine con b.md"`,
		"la propuesta y principal crearon este archivo": `"rule":"file","note":null`,
	} {
		e.tj.graftErr = &jigd.Error{Code: "Conflict", Message: "choca", Details: json.RawMessage(`{"reason":"merge","tip":9,"conflicts":[{"path":"b.md","base_hash":null,"mine_hash":"h1","theirs_hash":"h2","txs":[12],` + extra + `}]}`)}
		_, err := e.svc.Merge(e.ctx, e.p, "/equipo/app", e.carmen, pr.Number, revOf(e.ctx, e.svc, e.p, pr.Number))
		var need *proposals.ErrNeedsUpdate
		if !errors.As(err, &need) || len(need.Clashes) != 1 || !strings.HasPrefix(need.Clashes[0].Why, want) || strings.Contains(need.Clashes[0].Why, "jig resolve") {
			t.Errorf("%s: %v %+v", want, err, need)
		}
	}
}

// Lo demás que jig puede contestar al unir llega explicado, no como un error interno.
func TestMergeExplainsGraftErrors(t *testing.T) {
	e := newTrunkEnv(t)
	pr := e.propose("Guía", proposals.FileInput{Path: "docs/a.md", Content: []byte("a\n")})
	for want, je := range map[string]*jigd.Error{
		"parte protegida":             {Code: "InvalidArgument", Message: "este rango toca una zona", Details: json.RawMessage(`{"reason":"needs_squash"}`)},
		"en el proyecto como @7":      {Code: "InvalidArgument", Message: "ya está injertado", Details: json.RawMessage(`{"reason":"already_grafted","tx":7}`)},
		"dist/app.bin":                {Code: "InvalidArgument", Message: "solo entra código fuente: dist/app.bin", Details: json.RawMessage(`{"reason":"not_source"}`)},
		"todavía no puede hacer esto": {Code: jigd.CodeOutdated, Message: "jigd es demasiado viejo: no une sin carpeta"},
		"está ocupado":                {Code: "Busy", Message: "cola llena"},
	} {
		e.tj.graftErr = je
		_, err := e.svc.Merge(e.ctx, e.p, "/equipo/app", e.carmen, pr.Number, revOf(e.ctx, e.svc, e.p, pr.Number))
		if !proposals.IsUserError(err) || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", want, err)
		}
	}
}

// Una zona protegida retiene el injerto: la propuesta queda esperando la aprobación.
func TestGraftHeldByZone(t *testing.T) {
	e := newTrunkEnv(t)
	pr := e.propose("Guía", proposals.FileInput{Path: "docs/a.md", Content: []byte("a\n")})
	e.tj.holdBy = "A7"
	res, err := e.svc.Merge(e.ctx, e.p, "/equipo/app", e.carmen, pr.Number, revOf(e.ctx, e.svc, e.p, pr.Number))
	if err != nil || !res.Pending || res.Detail != "A7" || res.Tx != 0 {
		t.Fatalf("unir: %+v %v", res, err)
	}
}

// Una versión nueva no pide borrar lo que la anterior ya quitó del tronco (jig lo rechazaría).
func TestRevisionDoesNotDeleteTwice(t *testing.T) {
	e := newTrunkEnv(t)
	pr := e.propose("Quita util", proposals.FileInput{Path: "lib/util.go", Delete: true})
	tp := tproj("propuesta/1")
	if _, there := e.tj.trees[tp][e.tj.tips[tp]]["lib/util.go"]; there {
		t.Fatal("la versión 1 debía quitarlo del tronco")
	}
	if _, err := e.svc.AddRevision(e.ctx, e.p, e.ana, pr.Number, proposals.Input{Files: []proposals.FileInput{
		{Path: "lib/util.go", Delete: true}, {Path: "docs/a.md", Content: []byte("a\n")},
	}}); err != nil {
		t.Fatal(err)
	}
	row, err := e.q.LatestProposalTrunk(e.ctx, pr.ID)
	if err != nil || row.Rev != 2 || e.tj.trees[tp][e.tj.tips[tp]]["docs/a.md"] != "a\n" {
		t.Fatalf("la versión 2 debía entrar: %+v %v", row, err)
	}
}
