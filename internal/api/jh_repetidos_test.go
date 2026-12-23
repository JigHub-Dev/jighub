package api_test

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/automations"
	"jighub/internal/boards"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/labels"
)

// jh repeticiones: un agente que mantiene crea, lista, pausa, ajusta y borra con su token; la repetición queda limitada a él, y
// con un token sin project.settings o sin project.comment no se crea ninguna.
func TestJhRepeticiones(t *testing.T) {
	f := setup(t)
	c := conv.New(f.pool, f.q)
	l := labels.New(f.q, c)
	iss := issues.New(f.pool, f.q, c, l)
	f.a.SetAutomations(api.AutomationTools{Automations: automations.New(f.pool, f.q, authz.New(f.q), iss, l, boards.New(f.pool, f.q, iss, l), c)})
	f.botEnCerrado(t, "maintainer")
	base := f.servidor(t)
	jh := jhDe(t, base, f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectSettings, authz.ProjectComment, authz.UserRead))
	crear := []string{"repeticion", "crear", "acme/cerrado", "--titulo", "Revisar dependencias", "--cada", "semana", "--dia", "lunes", "--hora", "9", "--texto", "lista"}

	code, out := jh(crear...)
	if code != 0 || !strings.Contains(out, "no abre otro mientras") || !strings.Contains(out, "de @claude-ana") {
		t.Fatalf("crear: %d %s", code, out)
	}
	id := regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`).FindString(out)
	var limited, skip bool
	if err := f.pool.QueryRow(context.Background(), `SELECT token_kind = 'pat' AND NOT 'project.land' = ANY(token_perms), skip_if_open
FROM recurring_issues WHERE id = $1`, id).Scan(&limited, &skip); err != nil || !limited || !skip {
		t.Fatalf("guardada: %v %v %v", limited, skip, err)
	}
	for _, x := range []struct {
		args []string
		want string
	}{
		{[]string{"repeticiones", "acme/cerrado"}, "Revisar dependencias"},
		{[]string{"repeticion", "pausar", "acme/cerrado", id}, "pausada"},
		{[]string{"repeticion", "ajustar", "acme/cerrado", id, "--si-sigue-abierto", "abrir"}, "abre uno en cada fecha"},
		// Se cambia sin borrarla, y solo lo dicho.
		{[]string{"repeticion", "ajustar", "acme/cerrado", id, "--cada", "dos-semanas", "--dia", "lunes,jueves"}, "cada dos semanas, lunes y jueves a las 09:00 UTC"},
		{[]string{"repeticion", "encender", "acme/cerrado", id}, "activa"},
		{[]string{"repeticion", "borrar", "acme/cerrado", id}, "Borrada"},
	} {
		if code, out := jh(x.args...); code != 0 || !strings.Contains(out, x.want) {
			t.Fatalf("%v: %d %s", x.args, code, out)
		}
	}
	// Con responsables hace falta ordenar el trabajo, y su token no lo lleva: la repetición no puede más que él.
	if code, out := jh(append(crear, "--asignar", "ana")...); code != 4 {
		t.Errorf("responsables sin project.land: %d %s", code, out)
	}
	for name, perms := range map[string][]authz.Action{
		"sin project.settings": {authz.ProjectRead, authz.ProjectComment, authz.UserRead},
		"sin project.comment":  {authz.ProjectRead, authz.ProjectSettings, authz.UserRead},
	} {
		poco := jhDe(t, base, f.token(t, f.bot, f.ana, perms...))
		if code, out := poco(crear...); code != 4 {
			t.Errorf("%s: %d %s", name, code, out)
		}
	}
	ajeno := jhDe(t, base, f.otroAgente(t))
	if code, out := ajeno("repeticiones", "acme/cerrado"); code != 5 {
		t.Errorf("agente de otro dueño: %d %s", code, out)
	}
}

// Trabajo programado para el enjambre con jh: un agente no lo crea ni lo lanza, aunque mantenga; una persona sí, y lo que lanza
// entra en la cola.
func TestJhTrabajoProgramadoEsDePersonas(t *testing.T) {
	f := setup(t)
	c := conv.New(f.pool, f.q)
	l := labels.New(f.q, c)
	iss := issues.New(f.pool, f.q, c, l)
	f.a.SetAutomations(api.AutomationTools{Automations: automations.New(f.pool, f.q, authz.New(f.q), iss, l, boards.New(f.pool, f.q, iss, l), c)})
	f.botEnCerrado(t, "maintainer")
	base := f.servidor(t)
	perms := []authz.Action{authz.ProjectRead, authz.ProjectSettings, authz.ProjectComment, authz.ProjectLand, authz.UserRead}
	agent := jhDe(t, base, f.token(t, f.bot, f.ana, perms...))
	person := jhDe(t, base, f.token(t, f.ana, f.ana, perms...))
	plan := filepath.Join(t.TempDir(), "plan.json")
	if err := os.WriteFile(plan, []byte(`{"title":"Repaso","tasks":[{"id":"a","title":"mirar","queue":true}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	queued := []string{"repeticion", "crear", "acme/cerrado", "--titulo", "Dependencias", "--cada", "semana", "--dia", "lunes", "--hora", "9", "--cola"}
	planned := []string{"repeticion", "crear", "acme/cerrado", "--cada", "mes", "--dia", "1", "--hora", "3", "--plan", plan}
	for _, args := range [][]string{queued, planned} {
		if code, out := agent(args...); code != 4 {
			t.Fatalf("agente %v: %d %s", args, code, out)
		}
	}
	code, out := person(queued...)
	if code != 0 || !strings.Contains(out, "cola de agentes") {
		t.Fatalf("crear en cola: %d %s", code, out)
	}
	id := regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`).FindString(out)
	if code, out := person(planned...); code != 0 || !strings.Contains(out, "plan de 1 tareas") {
		t.Fatalf("crear el plan: %d %s", code, out)
	}
	if code, out := agent("repeticiones", "acme/cerrado"); code != 0 || !strings.Contains(out, "Dependencias") {
		t.Fatalf("el agente la ve: %d %s", code, out)
	}
	if code, out := agent("repeticion", "lanzar", "acme/cerrado", id); code != 4 {
		t.Fatalf("el agente lanza: %d %s", code, out)
	}
	if code, out := person("repeticion", "lanzar", "acme/cerrado", id); code != 0 || !strings.Contains(out, "Creado #1") {
		t.Fatalf("lanzar: %d %s", code, out)
	}
	var n int
	if err := f.pool.QueryRow(context.Background(), `SELECT count(*) FROM issue_queue WHERE project_id = $1`, f.priv.ID).Scan(&n); err != nil || n != 1 {
		t.Fatalf("en la cola: %d %v", n, err)
	}
}

// Por MCP valen las reglas de la API: a un agente, con project.land y todo, se le niega la cola y el plan al crear y al ajustar;
// la persona sin project.land tampoco; con él sí, y se quita igual que se puso.
func TestMCPTrabajoProgramadoEsDePersonas(t *testing.T) {
	f := setup(t)
	c := conv.New(f.pool, f.q)
	l := labels.New(f.q, c)
	iss := issues.New(f.pool, f.q, c, l)
	f.a.SetAutomations(api.AutomationTools{Automations: automations.New(f.pool, f.q, authz.New(f.q), iss, l, boards.New(f.pool, f.q, iss, l), c)})
	f.botEnCerrado(t, "maintainer")
	perms := []authz.Action{authz.ProjectRead, authz.ProjectSettings, authz.ProjectComment, authz.ProjectLand, authz.UserRead}
	agent := f.mcpReal(t, f.token(t, f.bot, f.ana, perms...))
	person := f.mcpReal(t, f.token(t, f.ana, f.ana, perms...))
	noLand := f.mcpReal(t, f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectSettings, authz.ProjectComment, authz.UserRead))

	weekly := func(extra map[string]any) map[string]any {
		m := map[string]any{"project": "acme/cerrado", "title": "Dependencias", "every": "week", "weekdays": []int{1}, "hour": 9}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	queued := weekly(map[string]any{"queue": true, "priority": "alta", "needs": []string{"go"}, "folders": []string{"internal/web"},
		"size": "grande", "level": "medio"})
	planned := weekly(map[string]any{"plan": []map[string]any{{"id": "a", "title": "mirar", "queue": true}}})
	for name, args := range map[string]map[string]any{"cola": queued, "plan": planned} {
		for who, call := range map[string]func(string, map[string]any) (string, bool){"agente": agent, "sin project.land": noLand} {
			if out, failed := call("create_recurring_issue", args); !failed || !strings.Contains(out, "una persona") {
				t.Fatalf("%s, %s: %v %s", who, name, failed, out)
			}
		}
	}

	// Una repetición suelta sí la crea el agente, pero no la mete en la cola ni la convierte en plan.
	out, failed := agent("create_recurring_issue", weekly(nil))
	if failed {
		t.Fatalf("suelta: %s", out)
	}
	id := regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`).FindString(out)
	set := func(extra map[string]any) map[string]any {
		m := map[string]any{"project": "acme/cerrado", "id": id}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	for _, extra := range []map[string]any{{"queue": true}, {"plan": []map[string]any{{"id": "a", "title": "mirar"}}}} {
		if out, failed := agent("set_recurring_issue", set(extra)); !failed || !strings.Contains(out, "una persona") {
			t.Fatalf("el agente ajusta %v: %v %s", extra, failed, out)
		}
	}
	out, failed = person("set_recurring_issue", set(map[string]any{"queue": true, "priority": "alta", "size": "grande"}))
	if failed || !strings.Contains(out, "cola de agentes, prioridad alta") || !strings.Contains(out, "talla «grande»") {
		t.Fatalf("a la cola: %v %s", failed, out)
	}
	// Ya es trabajo para el enjambre: el agente no la toca.
	if out, failed := agent("set_recurring_issue", set(map[string]any{"enabled": false})); !failed {
		t.Fatalf("el agente la pausa: %s", out)
	}
	if out, failed := person("set_recurring_issue", set(map[string]any{"queue": false})); failed || strings.Contains(out, "cola de agentes") {
		t.Fatalf("fuera de la cola: %v %s", failed, out)
	}
	if out, failed := person("create_recurring_issue", planned); failed || !strings.Contains(out, "(a la cola)") {
		t.Fatalf("crear el plan: %v %s", failed, out)
	}
}
