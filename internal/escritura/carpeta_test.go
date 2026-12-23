package escritura

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"jighub/internal/jigd"
)

// historia es un tronco de juguete: las carpetas de cada @N y lo que contesta `diff` por rango.
type historia struct {
	dirs map[uint64]map[string][]jigd.TreeEntry
	diff map[[2]uint64][]jigd.FileDiff
}

func (h historia) Tree(_ context.Context, _ string, tx uint64, path string) (jigd.Tree, error) {
	e, ok := h.dirs[tx][path]
	if !ok {
		return jigd.Tree{}, &jigd.Error{Code: "NotFound", Message: "no existe"}
	}
	return jigd.Tree{Tx: tx, Path: path, Entries: e}, nil
}

func (h historia) DiffRange(_ context.Context, _ string, from, to uint64, _ string, _ bool) (jigd.Diff, error) {
	return jigd.Diff{Files: h.diff[[2]uint64{from, to}]}, nil
}

func (h historia) ReadFile(_ context.Context, _ string, _ uint64, path string, _ int64) ([]byte, jigd.CatInfo, error) {
	return []byte("de " + path), jigd.CatInfo{}, nil
}

func archivo(name, mode string) jigd.TreeEntry {
	return jigd.TreeEntry{Name: name, Kind: "file", Size: 4, Mode: mode}
}

var carpeta = jigd.TreeEntry{Name: "d", Kind: "dir"}

// En @1 d tiene a, b y run; en @2: a cambió, b se movió fuera, run perdió el permiso, c es nuevo y entra.txt vino de fuera.
func dePrueba() historia {
	return historia{
		dirs: map[uint64]map[string][]jigd.TreeEntry{
			1: {"": {carpeta}, "d": {archivo("a", "0644"), archivo("b", "0644"), archivo("run", "0755")}},
			2: {"": {carpeta}, "d": {archivo("a", "0644"), archivo("c", "0644"), archivo("entra.txt", "0644"), archivo("run", "0644")}},
		},
		diff: map[[2]uint64][]jigd.FileDiff{{1, 2}: {
			{Path: "d/a", Op: "modify"},
			{Path: "fuera/b", OldPath: "d/b", Op: "rename"},
			{Path: "d/c", Op: "add"},
			{Path: "d/entra.txt", OldPath: "entra.txt", Op: "rename"},
			{Path: "d/run", Op: "modify"},
		}},
	}
}

var amplio = Limits{Files: 10, Bytes: 1000, FileBytes: 100}

func TestPlanDeCarpeta(t *testing.T) {
	h := dePrueba()
	plan, err := PlanFolder(context.Background(), h, "p", "d", 1, 2, 0, amplio)
	if err != nil {
		t.Fatal(err)
	}
	var got [][3]string
	for _, s := range plan.Steps {
		got = append(got, [3]string{s.Path, s.Action, s.Moved})
	}
	want := [][3]string{{"d/a", FolderChange, ""}, {"d/b", FolderRecreate, "fuera/b"}, {"d/c", FolderDelete, ""}, {"d/entra.txt", FolderDelete, "entra.txt"}, {"d/run", FolderChange, ""}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("pasos: %v", got)
	}
	changes, err := plan.Load(context.Background(), h, "p", amplio)
	if err != nil {
		t.Fatal(err)
	}
	if !changes[4].Executable || !changes[4].ExactMode || changes[0].Executable || !changes[2].Delete || string(changes[1].Content) != "de d/b" {
		t.Errorf("envío: %+v", changes)
	}
}

func TestPlanDeCarpetaTodoONada(t *testing.T) {
	h := dePrueba()
	no := func(nombre, code string, at, seen uint64, dir string, lim Limits) {
		t.Helper()
		_, err := PlanFolder(context.Background(), h, "p", dir, at, 2, seen, lim)
		var r *Refusal
		if !errors.As(err, &r) || r.Code != code {
			t.Errorf("%s: %v", nombre, err)
		}
	}
	no("el proyecto entero", "invalid", 1, 0, "", amplio)
	no("un @N futuro", "not_found", 3, 0, "d", amplio)
	no("no existía", "not_found", 1, 0, "otra", amplio)
	no("ya está igual", "nothing_to_restore", 2, 0, "d", amplio)
	no("cambió desde que se miró", "conflict", 1, 1, "d", amplio)
	no("demasiados archivos", "too_many_files", 1, 0, "d", Limits{Files: 4, Bytes: 1000, FileBytes: 100})
	no("demasiado contenido", "too_large", 1, 0, "d", Limits{Files: 10, Bytes: 11, FileBytes: 100})
	no("un archivo grande", "invalid_paths", 1, 0, "d", Limits{Files: 10, Bytes: 1000, FileBytes: 3})

	h.dirs[2]["d"][0] = jigd.TreeEntry{Name: "a", Kind: "symlink"}
	no("un enlace", "invalid_paths", 1, 0, "d", amplio)
}
