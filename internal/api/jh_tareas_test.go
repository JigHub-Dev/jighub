package api_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/store"
	"jighub/internal/tasks"
)

// conTareas conecta las ejecuciones de tareas con un jigd falso.
func (f *fixture) conTareas(t *testing.T, handler func(op string, args map[string]any) (any, string)) *tasks.Runs {
	t.Helper()
	jd := fakeJigd(t, handler)
	az := authz.New(f.q)
	sec := tasks.NewSecrets(f.pool, f.q, az, []byte("0123456789abcdef0123456789abcdef"))
	runs := tasks.NewRuns(tasks.RunsConfig{Pool: f.pool, Authz: az, Jig: jd, Secrets: sec, BaseURL: "https://hub.example.com", DataDir: t.TempDir()})
	f.a.SetTools(api.Tools{JD: jd, TaskRuns: runs})
	return runs
}

// ejecucionHecha deja una ejecución terminada, con su salida y un archivo.
func (f *fixture) ejecucionHecha(t *testing.T, runs *tasks.Runs, p store.Project) store.TaskRun {
	t.Helper()
	ctx := context.Background()
	run, err := f.q.CreateTaskRun(ctx, store.CreateTaskRunParams{ProjectID: p.ID, Task: "revisar", Tx: 3, Fingerprint: "huella",
		Params: []byte(`{"entorno":"pruebas"}`), SecretNames: []string{}, TriggerKind: tasks.TriggerManual, ActorID: &f.ana.ID, ActorName: "ana"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.q.FinishTaskRun(ctx, store.FinishTaskRunParams{ID: run.ID, State: tasks.RunOK, Output: "salida secreta de la tarea\n"}); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte("hola\n"))
	row, err := f.q.PutTaskFile(ctx, store.PutTaskFileParams{RunID: run.ID, Path: "dist/informe.txt", Size: 5, Sha256: hex.EncodeToString(sum[:])})
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(runs.DataDir, "runs", p.ID.String(), run.ID.String())
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, row.ID.String()), []byte("hola\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return run
}

// jh tarea: un agente miembro ve las ejecuciones, su registro y sus archivos; quien no es miembro, y el agente de otro dueño, nada.
func TestJhTareasLeer(t *testing.T) {
	f := setup(t)
	runs := f.conTareas(t, func(string, map[string]any) (any, string) { return nil, "InvalidArgument" })
	f.botEnCerrado(t, "contributor")
	cerrada := f.ejecucionHecha(t, runs, f.priv)
	abierta := f.ejecucionHecha(t, runs, f.pub)
	base := f.servidor(t)
	jh := jhDe(t, base, f.token(t, f.bot, f.ana, authz.ProjectRead, authz.UserRead))
	id := cerrada.ID.String()
	for _, c := range []struct {
		args  []string
		tiene []string
	}{
		{[]string{"tarea", "ejecuciones", "acme/cerrado"}, []string{id, "revisar", "@3", "bien"}},
		{[]string{"tarea", "ver", "acme/cerrado", id}, []string{"salida secreta", "dist/informe.txt", "Parámetro entorno = pruebas"}},
		{[]string{"tarea", "registro", "acme/cerrado", id}, []string{"salida secreta de la tarea"}},
		{[]string{"tarea", "registro", "acme/cerrado", id, "--buscar", "SECRETA|panic"}, []string{"Casan 1 de 1", "1: salida secreta de la tarea"}},
		{[]string{"tarea", "registro", "acme/cerrado", id, "--desde", "5"}, []string{"no hay nada desde la 5"}},
		{[]string{"tarea", "registro", "acme/cerrado", id, "--seguir"}, []string{"salida secreta de la tarea", "bien"}},
	} {
		code, out := jh(c.args...)
		if code != 0 {
			t.Fatalf("%v: %d %s", c.args, code, out)
		}
		for _, want := range c.tiene {
			if !strings.Contains(out, want) {
				t.Errorf("%v: falta %q en:\n%s", c.args, want, out)
			}
		}
	}
	for _, filtro := range [][]string{{"--tarea", "revisar"}, {"--estado", "ok"}, {"--quien", "@ana"}, {"--cambio", "@3"}, {"--salio", "manual"}} {
		if code, out := jh(append([]string{"tarea", "ejecuciones", "acme/cerrado"}, filtro...)...); code != 0 || !strings.Contains(out, id) {
			t.Errorf("%v: %d %s", filtro, code, out)
		}
	}
	for _, filtro := range [][]string{{"--tarea", "otra"}, {"--estado", "failed"}, {"--quien", "nadie"}, {"--cambio", "4"}, {"--salio", "auto"}} {
		if code, out := jh(append([]string{"tarea", "ejecuciones", "acme/cerrado"}, filtro...)...); code != 0 || strings.Contains(out, id) {
			t.Errorf("%v: %d %s", filtro, code, out)
		}
	}
	if code, out := jh("tarea", "ejecuciones", "acme/cerrado", "--estado", "raro"); code != 7 {
		t.Errorf("estado que no existe: %d %s", code, out)
	}
	carpeta := t.TempDir()
	if code, out := jh("tarea", "bajar", "acme/cerrado", id, "--en", carpeta); code != 0 {
		t.Fatalf("tarea bajar: %d %s", code, out)
	}
	if b, err := os.ReadFile(filepath.Join(carpeta, "informe.txt")); err != nil || string(b) != "hola\n" {
		t.Errorf("archivo bajado: %q %v", b, err)
	}

	carla, err := f.q.CreateUser(context.Background(), store.CreateUserParams{Handle: "carla", DisplayName: "Carla"})
	if err != nil {
		t.Fatal(err)
	}
	for nombre, caso := range map[string]struct{ token, proyecto, id string }{
		"el agente de otro dueño":           {f.otroAgente(t), "acme/cerrado", id},
		"un token sin project.read":         {f.token(t, f.bot, f.ana, authz.UserRead), "acme/cerrado", id},
		"quien no es miembro de un público": {f.token(t, carla, carla, authz.ProjectRead, authz.UserRead), "acme/abierto", abierta.ID.String()},
	} {
		otro := jhDe(t, base, caso.token)
		for _, args := range [][]string{{"tarea", "ejecuciones", caso.proyecto}, {"tarea", "ver", caso.proyecto, caso.id},
			{"tarea", "registro", caso.proyecto, caso.id}, {"tarea", "bajar", caso.proyecto, caso.id, "--en", t.TempDir()}} {
			if code, out := otro(args...); code != 5 || strings.Contains(out, "salida secreta") {
				t.Errorf("%s, %v: %d %s", nombre, args, code, out)
			}
		}
	}
}

// jh tarea ejecutar, repetir y cancelar: un agente lanza solo lo aceptado y sin secretos, sobre la punta; nadie sin permiso ni de
// otro dueño.
func TestJhTareasLanzar(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	var enviados []map[string]any
	var mu sync.Mutex
	table := map[string]any{
		"revisar":  map[string]any{"run": "true", "params": map[string]any{"entorno": map[string]any{"options": []any{"pruebas", "produccion"}}}},
		"publicar": map[string]any{"run": "true", "secrets": []any{"TOKEN_PUBLICAR"}},
		"nueva":    map[string]any{"run": "curl example.com"},
	}
	runs := f.conTareas(t, func(op string, args map[string]any) (any, string) {
		mu.Lock()
		defer mu.Unlock()
		switch op {
		case "task_list":
			var list []any
			for name, tb := range table {
				list = append(list, map[string]any{"name": name, "table": tb})
			}
			return map[string]any{"tx": 3, "tasks": list}, ""
		case "job_submit":
			enviados = append(enviados, args)
			return map[string]any{"job_id": "j1"}, ""
		case "job_status":
			return map[string]any{"state": "queued"}, ""
		case "job_cancel", "project_info":
			return map[string]any{}, ""
		}
		return nil, "InvalidArgument"
	})
	defs, err := tasks.Load(ctx, runs.Jig, "cerrado", 0)
	if err != nil {
		t.Fatal(err)
	}
	aceptar := func(name string) {
		d, _ := defs.Find(name)
		if err := runs.Secrets.Accept(ctx, authz.ActorOf(f.ana), f.priv, d, defs.Tx, d.Fingerprint(), "203.0.113.1"); err != nil {
			t.Fatal(err)
		}
	}
	aceptar("revisar")
	aceptar("publicar")
	f.botEnCerrado(t, "contributor")
	base := f.servidor(t)
	jh := jhDe(t, base, f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectLand, authz.UserRead))

	if code, out := jh("tareas", "acme/cerrado"); code != 0 || !strings.Contains(out, "revisar  la puedes lanzar") ||
		!strings.Contains(out, "publicar  no la puedes lanzar") || !strings.Contains(out, "nueva  no la puedes lanzar") {
		t.Errorf("tareas: %d %s", code, out)
	}
	for _, args := range [][]string{
		{"tarea", "ejecutar", "acme/cerrado", "publicar"}, // con secretos, aunque esté aceptada
		{"tarea", "ejecutar", "acme/cerrado", "nueva"},    // sin aceptar
	} {
		if code, out := jh(args...); code != 4 {
			t.Errorf("%v: %d %s", args, code, out)
		}
	}
	for _, params := range []string{`{"otro":"x"}`, `{"entorno":"otro"}`} {
		if code, out := jh("tarea", "ejecutar", "acme/cerrado", "revisar", "--params", params); code != 7 {
			t.Errorf("parámetros %s: %d %s", params, code, out)
		}
	}
	if len(enviados) != 0 {
		t.Fatalf("se encoló lo que no se podía: %v", enviados)
	}
	if code, out := jh("tarea", "ejecutar", "acme/cerrado", "revisar", "--params", `{"entorno":"produccion"}`); code != 0 || !strings.Contains(out, "revisar") {
		t.Fatalf("ejecutar: %d %s", code, out)
	}
	list, err := runs.List(ctx, f.priv, tasks.Filter{})
	if err != nil || len(list) != 1 || list[0].Tx != 3 || *list[0].ActorID != f.bot.ID {
		t.Fatalf("ejecución: %v %+v", err, list)
	}
	id := list[0].ID.String()
	var n int
	if err := f.pool.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE action = 'task.run.requested' AND actor_id = $1 AND actor_kind = 'agent'`, f.bot.ID).Scan(&n); err != nil || n != 1 {
		t.Errorf("auditoría con el agente: %d %v", n, err)
	}

	sinLand := jhDe(t, base, f.token(t, f.bot, f.ana, authz.ProjectRead, authz.UserRead))
	ajeno := jhDe(t, base, f.otroAgente(t))
	for nombre, caso := range map[string]struct {
		jh   func(...string) (int, string)
		code int
	}{"sin project.land": {sinLand, 4}, "de otro dueño": {ajeno, 5}} {
		for _, args := range [][]string{{"tarea", "ejecutar", "acme/cerrado", "revisar"}, {"tarea", "repetir", "acme/cerrado", id}, {"tarea", "cancelar", "acme/cerrado", id}} {
			if code, out := caso.jh(args...); code != caso.code {
				t.Errorf("%s, %v: %d %s", nombre, args, code, out)
			}
		}
	}

	if code, out := jh("tarea", "cancelar", "acme/cerrado", id); code != 0 || !strings.Contains(out, "cancelada") {
		t.Fatalf("cancelar: %d %s", code, out)
	}
	if code, out := jh("tarea", "repetir", "acme/cerrado", id); code != 0 {
		t.Fatalf("repetir: %d %s", code, out)
	}
	// La de otra cuenta no la cancela.
	deAna := f.ejecucionHecha(t, runs, f.priv)
	if code, out := jh("tarea", "cancelar", "acme/cerrado", deAna.ID.String()); code != 4 {
		t.Errorf("cancelar la de otro: %d %s", code, out)
	}
	// Si la definición cambia en la punta, ya no vale lo aceptado.
	mu.Lock()
	table["revisar"] = map[string]any{"run": "otra cosa"}
	mu.Unlock()
	if code, out := jh("tarea", "ejecutar", "acme/cerrado", "revisar"); code != 4 {
		t.Errorf("definición cambiada: %d %s", code, out)
	}
}

// jh tareas: en un proyecto sin máquinas, lo que corre solo dice por qué no se lanza; lo que se lanza a mano, no.
func TestJhTareasSinMaquina(t *testing.T) {
	f := setup(t)
	f.conTareas(t, func(op string, _ map[string]any) (any, string) {
		switch op {
		case "task_list":
			return map[string]any{"tx": 3, "tasks": []any{
				map[string]any{"name": "nocturna", "table": map[string]any{"run": "true", "at": "03:00"}},
				map[string]any{"name": "revisar", "table": map[string]any{"run": "true"}}}}, ""
		case "project_info":
			return map[string]any{}, ""
		}
		return nil, "InvalidArgument"
	})
	f.botEnCerrado(t, "contributor")
	jh := jhDe(t, f.servidor(t), f.token(t, f.bot, f.ana, authz.ProjectRead, authz.UserRead))
	code, out := jh("tareas", "acme/cerrado")
	if code != 0 || strings.Count(out, "no tiene ninguna máquina registrada") != 1 ||
		strings.Index(out, "no tiene ninguna máquina registrada") > strings.Index(out, "revisar") {
		t.Errorf("tareas sin máquina: %d %s", code, out)
	}
}

// jh tarea borrar: lo que no vuelve es de una persona que administra, con su sesión o con su token; un agente nunca.
func TestJhTareaBorrar(t *testing.T) {
	f := setup(t)
	runs := f.conTareas(t, func(string, map[string]any) (any, string) { return nil, "InvalidArgument" })
	f.botEnCerrado(t, "contributor")
	run := f.ejecucionHecha(t, runs, f.priv)
	id := run.ID.String()
	base := f.servidor(t)
	todo := []authz.Action{authz.ProjectRead, authz.ProjectSettings, authz.UserRead}

	bot := jhDe(t, base, f.token(t, f.bot, f.ana, todo...))
	if code, out := bot("tarea", "borrar", "acme/cerrado", id, "--confirmar"); code != 4 {
		t.Errorf("un agente: %d %s", code, out)
	}
	soloLee := jhDe(t, base, f.token(t, f.ana, f.ana, authz.ProjectRead, authz.UserRead))
	if code, out := soloLee("tarea", "borrar", "acme/cerrado", id, "--confirmar"); code != 4 {
		t.Errorf("sin project.settings: %d %s", code, out)
	}
	ajeno := jhDe(t, base, f.token(t, f.beto, f.beto, todo...))
	if code, out := ajeno("tarea", "borrar", "acme/cerrado", id, "--confirmar"); code != 5 {
		t.Errorf("sin acceso: %d %s", code, out)
	}
	if _, err := runs.Get(context.Background(), f.priv, run.ID); err != nil {
		t.Fatalf("ninguno de esos la borra: %v", err)
	}
	ana := jhDe(t, base, f.token(t, f.ana, f.ana, todo...))
	// Quien administra los dos proyectos tampoco la borra a través del que no es el suyo.
	if err := f.q.SetProjectUserRole(context.Background(), store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: f.pub.ID, UserID: &f.ana.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	if code, out := ana("tarea", "borrar", "acme/abierto", id, "--confirmar"); code != 5 {
		t.Errorf("de otro proyecto: %d %s", code, out)
	}
	if code, out := ana("tarea", "borrar", "acme/cerrado", id); code == 0 || !strings.Contains(out, "--confirmar") {
		t.Errorf("sin confirmar: %d %s", code, out)
	}
	if _, err := runs.Get(context.Background(), f.priv, run.ID); err != nil {
		t.Fatalf("sin confirmar o por otro proyecto no se borra: %v", err)
	}
	if code, out := ana("tarea", "borrar", "acme/cerrado", id, "--confirmar"); code != 0 || !strings.Contains(out, "Borrada.") {
		t.Fatalf("la dueña: %d %s", code, out)
	}
	if code, out := ana("tarea", "ver", "acme/cerrado", id); code != 5 {
		t.Errorf("ya no está: %d %s", code, out)
	}
}
