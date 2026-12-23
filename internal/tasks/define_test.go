package tasks_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"jighub/internal/jigd"
	"jighub/internal/tasks"
)

type defsFalsas struct {
	list jigd.TaskList
	err  error
}

func (f defsFalsas) TaskList(context.Context, string, uint64) (jigd.TaskList, error) {
	return f.list, f.err
}

func leer(t *testing.T, name string, table map[string]any) tasks.Definition {
	t.Helper()
	d, err := tasks.Load(context.Background(), defsFalsas{list: jigd.TaskList{Tx: 7, Tasks: []jigd.TaskTable{{Name: name, Table: table}}}}, "web", 0)
	if err != nil {
		t.Fatal(err)
	}
	got, ok := d.Find(name)
	if !ok || d.Tx != 7 {
		t.Fatalf("no se leyó %q: %+v", name, d)
	}
	return got
}

func publicar() map[string]any {
	return map[string]any{
		"run": "bash scripts/publicar.sh", "runs_on": []any{"linux"}, "secrets": []any{"TOKEN_PUBLICAR"}, "on": []any{"release"},
		"at": "03:00", "days": []any{"mon"},
		"params": map[string]any{"entorno": map[string]any{"default": "pruebas", "options": []any{"pruebas", "produccion"}}},
	}
}

func TestDefinicionCompleta(t *testing.T) {
	d := leer(t, "publicar", publicar())
	if d.Problem != "" || d.TimeoutS != tasks.DefaultTimeout || !d.HasSecrets() || !d.Triggered(tasks.EventRelease) || d.Triggered(tasks.EventLand) {
		t.Fatalf("definición: %+v", d)
	}
	env, err := d.Env(map[string]string{"entorno": "produccion"})
	if err != nil || env["PARAM_ENTORNO"] != "produccion" {
		t.Fatalf("env: %v %v", env, err)
	}
	if env, err = d.Env(nil); err != nil || env["PARAM_ENTORNO"] != "pruebas" {
		t.Fatalf("por omisión: %v %v", env, err)
	}
	for _, given := range []map[string]string{{"entorno": "otro"}, {"nada": "x"}} {
		if _, err := d.Env(given); err == nil {
			t.Fatalf("se admitió %v", given)
		}
	}
	lunes := time.Date(2026, 12, 21, 3, 30, 0, 0, time.UTC)
	if slot, ok := d.Due(lunes); !ok || slot.Hour() != 3 || slot.Minute() != 0 {
		t.Fatalf("horario del lunes: %v %v", slot, ok)
	}
	if _, ok := d.Due(lunes.Add(-time.Hour)); ok {
		t.Fatal("antes de la hora no toca")
	}
	if _, ok := d.Due(lunes.AddDate(0, 0, 1)); ok {
		t.Fatal("el martes no toca")
	}
}

func TestHuellaDeLaDefinicion(t *testing.T) {
	base := leer(t, "publicar", publicar()).Fingerprint()
	same := publicar()
	same["timeout_s"] = float64(60) // no entra en la huella
	if leer(t, "publicar", same).Fingerprint() != base {
		t.Fatal("el tiempo máximo no cambia lo aceptado")
	}
	for key, value := range map[string]any{
		"run": "bash otra.sh", "secrets": []any{"TOKEN_PUBLICAR", "OTRO_TOKEN"}, "on": []any{"land"}, "runs_on": []any{"mac"},
		"params": map[string]any{"entorno": map[string]any{"default": "produccion", "options": []any{"pruebas", "produccion"}}},
	} {
		changed := publicar()
		changed[key] = value
		if leer(t, "publicar", changed).Fingerprint() == base {
			t.Errorf("cambiar %s no cambió la huella", key)
		}
	}
}

func TestDefinicionQueNoVale(t *testing.T) {
	for name, table := range map[string]map[string]any{
		"sin orden":         {},
		"secreto reservado": {"run": "x", "secrets": []any{"JIG_TOKEN"}},
		"disparador":        {"run": "x", "on": []any{"push"}},
		"hora":              {"run": "x", "at": "3:00"},
		"días sin hora":     {"run": "x", "days": []any{"mon"}},
		"tiempo":            {"run": "x", "timeout_s": float64(tasks.MaxTimeout + 1)},
		"parámetro":         {"run": "x", "params": map[string]any{"a": map[string]any{"default": "z", "options": []any{"b"}}}},
	} {
		d := leer(t, "t", table)
		if d.Problem == "" || d.Runnable() == nil {
			t.Errorf("%s: se dio por buena %+v", name, d)
		}
	}
}

func TestGrupoDeConcurrencia(t *testing.T) {
	base := leer(t, "t", map[string]any{"run": "x"})
	if base.Group() != "" {
		t.Fatalf("sin entorno ni grupo: %q", base.Group())
	}
	env := leer(t, "t", map[string]any{"run": "x", "environment": "produccion"})
	if env.Group() != "produccion" {
		t.Fatalf("grupo del entorno: %q", env.Group())
	}
	own := leer(t, "t", map[string]any{"run": "x", "environment": "produccion", "concurrency": "otro", "replace_waiting": true})
	if own.Problem != "" || own.Group() != "otro" || !own.ReplaceWaiting || own.Fingerprint() == env.Fingerprint() {
		t.Fatalf("grupo declarado: %+v", own)
	}
	for name, table := range map[string]map[string]any{
		"grupo que no es texto":     {"run": "x", "concurrency": true},
		"nombre de grupo":           {"run": "x", "concurrency": "a b"},
		"replace_waiting sin grupo": {"run": "x", "replace_waiting": true},
		"replace_waiting de texto":  {"run": "x", "concurrency": "g", "replace_waiting": "si"},
	} {
		if d := leer(t, "t", table); d.Problem == "" {
			t.Errorf("%s: se dio por buena %+v", name, d)
		}
	}
}

func TestOrdenEntreTareas(t *testing.T) {
	tabla := func(needs ...any) map[string]any { return map[string]any{"run": "x", "needs": needs} }
	d, err := tasks.Load(context.Background(), defsFalsas{list: jigd.TaskList{Tx: 7, Tasks: []jigd.TaskTable{
		{Name: "a", Table: tabla()}, {Name: "b", Table: tabla("a")},
		{Name: "c", Table: tabla("d")}, {Name: "d", Table: tabla("c")},
		{Name: "solo", Table: tabla("solo")}, {Name: "falta", Table: tabla("nadie")}, {Name: "doble", Table: tabla("a", "a")},
		{Name: "tras-el-ciclo", Table: tabla("c")},
	}}}, "web", 0)
	if err != nil {
		t.Fatal(err)
	}
	for name, ok := range map[string]bool{"a": true, "b": true, "c": false, "d": false, "solo": false, "falta": false, "doble": false, "tras-el-ciclo": true} {
		got, _ := d.Find(name)
		if (got.Problem == "") != ok {
			t.Errorf("%s: %q", name, got.Problem)
		}
	}
	if leer(t, "t", tabla()).Fingerprint() != leer(t, "t", map[string]any{"run": "x"}).Fingerprint() {
		t.Error("una lista vacía no cambia lo aceptado")
	}
}

func TestJigQueNoSabeDeTareas(t *testing.T) {
	_, err := tasks.Load(context.Background(), defsFalsas{err: &jigd.Error{Code: jigd.CodeOutdated, Message: "viejo"}}, "web", 0)
	if !errors.Is(err, tasks.ErrNoSupport) {
		t.Fatalf("err = %v", err)
	}
}

func TestNombreDeSecreto(t *testing.T) {
	for _, ok := range []string{"TOKEN", "TOKEN_2", "AWS_SECRET_ACCESS_KEY"} {
		if err := tasks.CheckSecretName(ok); err != nil {
			t.Errorf("%s: %v", ok, err)
		}
	}
	for _, bad := range []string{"", "token", "2TOKEN", "_X", "PATH", "HOME", "SHELL", "TMPDIR", "RUSTUP_HOME", "BASH_ENV", "ENV", "IFS", "JIG_X", "PARAM_X", "LD_PRELOAD", "DYLD_X", "A-B", strings.Repeat("A", 129)} {
		if tasks.CheckSecretName(bad) == nil {
			t.Errorf("se admitió %q", bad)
		}
	}
}
