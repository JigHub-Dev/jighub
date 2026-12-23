package escritura

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"jighub/internal/jigd"
)

// d tiene a, run (ejecutable) y la subcarpeta s con b.
func paraMover() historia {
	return historia{dirs: map[uint64]map[string][]jigd.TreeEntry{2: {
		"":    {{Name: "d", Kind: "dir", Files: 3}, archivo("otro", "0644")},
		"d":   {archivo("a", "0644"), archivo("run", "0755"), {Name: "s", Kind: "dir", Files: 1}},
		"d/s": {archivo("b", "0644")},
	}}}
}

func rechazo(t *testing.T, err error) string {
	t.Helper()
	var no *Refusal
	if !errors.As(err, &no) {
		t.Fatalf("se esperaba un rechazo: %v", err)
	}
	return no.Code
}

func TestPlanDeMover(t *testing.T) {
	h, ctx := paraMover(), context.Background()
	plan, err := PlanMove(ctx, h, "p", "d", "e/d", false, 2, 0, amplio)
	if err != nil {
		t.Fatal(err)
	}
	var got [][2]string
	for _, s := range plan.Steps {
		got = append(got, [2]string{s.Path, s.To})
	}
	if want := [][2]string{{"d/a", "e/d/a"}, {"d/run", "e/d/run"}, {"d/s/b", "e/d/s/b"}}; !plan.Dir || !reflect.DeepEqual(got, want) {
		t.Fatalf("pasos: %v", got)
	}
	changes, moved, err := plan.Load(ctx, h, "p", amplio)
	if err != nil {
		t.Fatal(err)
	}
	if len(changes) != 6 || !changes[0].Delete || string(changes[1].Content) != "de d/a" || !changes[3].Executable || changes[1].Executable || len(moved) != 3 {
		t.Errorf("envío: %+v %v", changes, moved)
	}
	del, err := PlanMove(ctx, h, "p", "d", "", false, 2, 0, amplio)
	if err != nil {
		t.Fatal(err)
	}
	if changes, moved, err = del.Load(ctx, h, "p", amplio); err != nil || len(changes) != 3 || len(moved) != 0 || !changes[2].Delete {
		t.Errorf("eliminar: %+v %v %v", changes, moved, err)
	}
	for _, c := range []struct {
		from, to string
		lim      Limits
		code     string
	}{
		{"d", "otro", amplio, "exists"},
		{"d", "d/s/x", amplio, "invalid"},
		{"d", "d", amplio, "invalid"},
		{"no", "x", amplio, "not_found"},
		{"d", "e", Limits{Files: 5, Bytes: 1000, FileBytes: 100}, "too_many_files"},
		{"d", "e", Limits{Files: 10, Bytes: 5, FileBytes: 100}, "too_large"},
		{"d", "Otro", amplio, "invalid_paths"},
	} {
		_, err := PlanMove(ctx, h, "p", c.from, c.to, false, 2, 0, c.lim)
		if got := rechazo(t, err); got != c.code {
			t.Errorf("%s → %s: %s, se esperaba %s", c.from, c.to, got, c.code)
		}
	}
}

func TestPlanDeDuplicar(t *testing.T) {
	h, ctx := paraMover(), context.Background()
	plan, err := PlanMove(ctx, h, "p", "d", "e", true, 2, 0, amplio)
	if err != nil {
		t.Fatal(err)
	}
	changes, moved, err := plan.Load(ctx, h, "p", amplio)
	if err != nil {
		t.Fatal(err)
	}
	if len(changes) != 3 || changes[0].Delete || changes[0].Path != "e/a" || !changes[1].Executable || len(moved) != 3 {
		t.Errorf("la copia no borra nada y conserva el permiso: %+v %v", changes, moved)
	}
	_, err = PlanMove(ctx, h, "p", "d", "", true, 2, 0, amplio)
	if code := rechazo(t, err); code != "invalid" {
		t.Errorf("duplicar sin destino: %s", code)
	}
	_, err = PlanMove(ctx, h, "p", "d", "otro", true, 2, 0, amplio)
	if code := rechazo(t, err); code != "exists" {
		t.Errorf("no reemplaza: %s", code)
	}
}

func TestPlanDelPermiso(t *testing.T) {
	h, ctx := paraMover(), context.Background()
	plan, err := PlanMode(ctx, h, "p", "d/run", false, 2, 0, amplio)
	if err != nil {
		t.Fatal(err)
	}
	changes, moved, err := plan.Load(ctx, h, "p", amplio)
	if err != nil {
		t.Fatal(err)
	}
	if len(changes) != 1 || changes[0].Delete || changes[0].Executable || !changes[0].ExactMode || changes[0].Path != "d/run" || len(moved) != 1 {
		t.Errorf("solo el permiso: %+v %v", changes, moved)
	}
	_, err = PlanMode(ctx, h, "p", "d/a", false, 2, 0, amplio)
	if code := rechazo(t, err); code != "nothing_to_change" {
		t.Errorf("ya estaba así: %s", code)
	}
	_, err = PlanMode(ctx, h, "p", "d", true, 2, 0, amplio)
	if code := rechazo(t, err); code != "invalid" {
		t.Errorf("una carpeta: %s", code)
	}
}
