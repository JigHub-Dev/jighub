package proposals_test

import (
	"slices"
	"strings"
	"testing"

	"jighub/internal/jigd"
	"jighub/internal/proposals"
)

const lista = "# Lista\n\nuno\ndos\ntres\ncuatro\ncinco\nseis\nsiete\nocho\nnueve\n"

func (e *realEnv) landOnTrunk(motive string, files ...jigd.LandFile) {
	e.t.Helper()
	if _, err := e.c.Land(e.ctx, jigd.LandInput{Project: e.p.JigdProject, Base: e.tip(), Agent: "otra", Task: motive, Motive: motive, Files: files}); err != nil {
		e.t.Fatal(err)
	}
}

func (e *realEnv) editorUpload(number int, files ...proposals.FileInput) (proposals.Proposal, error) {
	e.t.Helper()
	return e.svc.AddRevision(e.ctx, e.p, e.ana, number, proposals.Input{FromEditor: true, RequireBase: true, BaseTx: e.tip(), Files: files})
}

func (e *realEnv) failing(number int, name string) (proposals.Check, bool) {
	e.t.Helper()
	pr, err := e.svc.Get(e.ctx, e.p, number)
	if err != nil {
		e.t.Fatal(err)
	}
	cs, err := e.svc.Checks(e.ctx, e.p, pr)
	if err != nil {
		e.t.Fatal(err)
	}
	for _, c := range cs {
		if c.Name == name && c.State == "fail" {
			return c, true
		}
	}
	return proposals.Check{}, false
}

// Con las mismas líneas cambiadas en los dos lados el editor trae las dos versiones entre marcas; con las marcas puestas no
// se sube nada, y una versión igual que la de antes avisa de que desharía lo de principal.
func TestChoqueSeResuelveConMarcas(t *testing.T) {
	e := newRealEnv(t, map[string]string{"a.txt": lista}, nil)
	mine := strings.Replace(lista, "dos\n", "DOS\n", 1)
	pr := e.propose("Cambio", map[string]string{"a.txt": mine})
	theirs := strings.Replace(strings.Replace(lista, "dos\n", "Dos\n", 1), "nueve\n", "NUEVE\n", 1)
	e.landOnTrunk("cambia dos y nueve", jigd.LandFile{Path: "a.txt", Content: []byte(theirs)})

	full, stale, err := e.svc.ContentsOnTip(e.ctx, e.p, pr)
	if err != nil || len(full) != 1 || len(stale) != 1 || !full[0].Marked {
		t.Fatalf("%+v %v %v", full, stale, err)
	}
	got := string(full[0].Content)
	want := "# Lista\n\nuno\n<<<<<<< original @2\nDos\n=======\nDOS\n>>>>>>> propuesta #1\ntres\ncuatro\ncinco\nseis\nsiete\nocho\nNUEVE\n"
	if got != want {
		t.Fatalf("con marcas:\n%s", got)
	}
	if _, err := e.editorUpload(1, proposals.FileInput{Path: "a.txt", Content: full[0].Content}); err == nil || !strings.Contains(err.Error(), "marcas") {
		t.Fatalf("con las marcas no se sube: %v", err)
	}
	// Subir lo de antes tal cual desharía el cambio de principal: se avisa.
	if _, err := e.editorUpload(1, proposals.FileInput{Path: "a.txt", Content: []byte(mine)}); err != nil {
		t.Fatal(err)
	}
	if c, ok := e.failing(1, "deshace"); !ok || !strings.Contains(c.Detail, "a.txt") {
		t.Fatalf("falta el aviso: %+v", c)
	}
	solved := strings.Replace(theirs, "Dos\n", "DOS\n", 1)
	if _, err := e.editorUpload(1, proposals.FileInput{Path: "a.txt", Content: []byte(solved)}); err != nil {
		t.Fatal(err)
	}
	if c, ok := e.failing(1, "deshace"); ok {
		t.Fatalf("aviso de más: %+v", c)
	}
}

// Si principal renombró el archivo, el editor trae el cambio puesto en el nombre nuevo y subirlo no revive el viejo.
func TestChoqueConArchivoRenombrado(t *testing.T) {
	e := newRealEnv(t, map[string]string{"viejo.txt": lista, "otro.txt": "x\n"}, nil)
	mine := strings.Replace(lista, "dos\n", "DOS\n", 1)
	pr := e.propose("Cambio", map[string]string{"viejo.txt": mine})
	e.landOnTrunk("renombra", jigd.LandFile{Path: "viejo.txt", Delete: true}, jigd.LandFile{Path: "nuevo.txt", Content: []byte(lista)})

	c, ok := e.failing(1, "aplica")
	if !ok || len(c.Clashes) != 1 || !strings.Contains(c.Clashes[0].Why, "nuevo.txt") {
		t.Fatalf("el porqué dice a dónde fue: %+v", c)
	}
	full, stale, err := e.svc.ContentsOnTip(e.ctx, e.p, pr)
	if err != nil || len(full) != 1 || len(stale) != 1 || full[0].Path != "nuevo.txt" || full[0].MovedFrom != "viejo.txt" || full[0].Marked || string(full[0].Content) != mine {
		t.Fatalf("%+v %v %v", full, stale, err)
	}
	up, err := e.editorUpload(1, proposals.FileInput{Path: "nuevo.txt", Content: full[0].Content})
	if err != nil {
		t.Fatal(err)
	}
	files, err := e.svc.Files(e.ctx, up, 0)
	if err != nil || len(files) != 1 || files[0].Path != "nuevo.txt" || files[0].Op != "modify" {
		t.Fatalf("%+v %v", files, err)
	}
}

// Si principal lo borró, se dice, y volver a subirlo avisa de que lo crea otra vez.
func TestChoqueConArchivoBorrado(t *testing.T) {
	e := newRealEnv(t, map[string]string{"viejo.txt": lista, "otro.txt": "x\n"}, nil)
	mine := strings.Replace(lista, "dos\n", "DOS\n", 1)
	pr := e.propose("Cambio", map[string]string{"viejo.txt": mine})
	e.landOnTrunk("borra", jigd.LandFile{Path: "viejo.txt", Delete: true})

	full, stale, err := e.svc.ContentsOnTip(e.ctx, e.p, pr)
	if err != nil || len(full) != 1 || len(stale) != 1 || !full[0].Gone {
		t.Fatalf("%+v %v %v", full, stale, err)
	}
	if _, err := e.editorUpload(1, proposals.FileInput{Path: "viejo.txt", Content: full[0].Content}); err != nil {
		t.Fatal(err)
	}
	if c, ok := e.failing(1, "deshace"); !ok || !strings.Contains(c.Detail, "viejo.txt") {
		t.Fatalf("falta el aviso: %+v", c)
	}
}

// Con KeepRest basta mandar lo que se resolvió: lo demás de la propuesta sigue, el archivo renombrado va con su nombre nuevo y
// lo que el tronco borró se puede sacar. FileOnTip lo da ya mezclado, también por el nombre de antes.
func TestChoqueSeResuelveMandandoSoloLoQueChoca(t *testing.T) {
	e := newRealEnv(t, map[string]string{"a.txt": lista, "viejo.txt": lista, "otro.txt": "x\n", "fuera.txt": "y\n"}, nil)
	mine := strings.Replace(lista, "dos\n", "DOS\n", 1)
	pr := e.propose("Cambio", map[string]string{"a.txt": mine, "viejo.txt": mine, "otro.txt": "z\n", "fuera.txt": "w\n"})
	e.landOnTrunk("cambia", jigd.LandFile{Path: "a.txt", Content: []byte(strings.Replace(lista, "dos\n", "Dos\n", 1))},
		jigd.LandFile{Path: "viejo.txt", Delete: true}, jigd.LandFile{Path: "nuevo.txt", Content: []byte(lista)}, jigd.LandFile{Path: "fuera.txt", Delete: true})

	clashing, found, err := e.svc.FileOnTip(e.ctx, e.p, pr, "a.txt")
	if err != nil || !found || !clashing.Marked || clashing.Tip != 2 {
		t.Fatalf("a.txt: %+v %v %v", clashing, found, err)
	}
	moved, found, err := e.svc.FileOnTip(e.ctx, e.p, pr, "viejo.txt")
	if err != nil || !found || moved.Path != "nuevo.txt" || moved.MovedFrom != "viejo.txt" || string(moved.Content) != mine {
		t.Fatalf("viejo.txt: %+v %v %v", moved, found, err)
	}
	upload := func(files ...proposals.FileInput) (proposals.Proposal, error) {
		return e.svc.AddRevision(e.ctx, e.p, e.ana, 1, proposals.Input{KeepRest: true, RequireBase: true, BaseTx: clashing.Tip, Files: files})
	}
	solved := proposals.FileInput{Path: "a.txt", Content: []byte(mine)}
	if _, err := upload(solved); err == nil || !strings.Contains(err.Error(), "fuera.txt") || !strings.Contains(err.Error(), "viejo.txt") {
		t.Fatalf("lo que sigue chocando se dice: %v", err)
	}
	up, err := upload(solved, proposals.FileInput{Path: "nuevo.txt", Content: moved.Content}, proposals.FileInput{Path: "fuera.txt", Delete: true})
	if err != nil {
		t.Fatal(err)
	}
	files, err := e.svc.Files(e.ctx, up, 0)
	var got []string
	for _, f := range files {
		got = append(got, f.Op+" "+f.Path)
	}
	slices.Sort(got)
	if err != nil || !slices.Equal(got, []string{"modify a.txt", "modify nuevo.txt", "modify otro.txt"}) {
		t.Fatalf("%v %v", got, err)
	}
}
