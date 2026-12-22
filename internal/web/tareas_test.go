package web_test

import (
	"context"
	"encoding/json"
	"net/url"
	"slices"
	"testing"
	"time"

	"jighub/internal/authz"
	"jighub/internal/config"
	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/tasks"
)

func TestTareasConUnJigQueNoLasSabe(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	expect(t, e.get(t, "/equipo/jig/tareas"), 200, "Todavía no se ejecuta nada")
	// Apagada del todo: ni «Ejecutar» crea nada ni el reloj falla o encola.
	expect(t, e.postForm(t, "/equipo/jig/tareas/ejecutar", url.Values{"task": {"revisar"}, "tx": {"3"}}), 303)
	ctx := context.Background()
	org, err := e.q.GetOrgBySlug(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	p, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	// El jig de juguete no contesta `project_info`: un jig de verdad sí, aunque sea viejo.
	lastJigd.mu.Lock()
	lastJigd.hook = func(op string, _ map[string]any) (any, *jigd.Error, bool) {
		return map[string]any{}, nil, op == "project_info"
	}
	lastJigd.mu.Unlock()
	for range 2 {
		if err := e.srv.TaskRuns().Trigger(authz.AsSystem(ctx), p, time.Now()); err != nil {
			t.Fatalf("el reloj falla con un jig sin tareas: %v", err)
		}
		if err := e.srv.TaskRuns().Tick(ctx); err != nil {
			t.Fatal(err)
		}
	}
	lastJigd.mu.Lock()
	defer lastJigd.mu.Unlock()
	if !slices.Contains(lastJigd.ops, "task_list") {
		t.Fatal("no se llegó a preguntar a jig por las tareas")
	}
	if n := taskRows(t, e, "true"); n != 0 || slices.Contains(lastJigd.ops, "job_submit") {
		t.Fatalf("se creó o encoló algo: %d ejecuciones, %v", n, lastJigd.ops)
	}
}

func TestTareasSecretoNoVuelveALaPagina(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	const value = "valor-que-no-debe-salir"
	w := e.postForm(t, "/equipo/jig/tareas/secretos", url.Values{"nombre": {"TOKEN_PUBLICAR"}, "secreto": {value}})
	expect(t, w, 303)
	page := expect(t, e.get(t, "/equipo/jig/tareas/secretos"), 200, "TOKEN_PUBLICAR")
	unseen(t, page, value)
	var sealed []byte
	if err := e.pl.QueryRow(context.Background(), `SELECT sealed FROM task_secrets WHERE name = 'TOKEN_PUBLICAR'`).Scan(&sealed); err != nil {
		t.Fatal(err)
	}
	unseen(t, string(sealed), value)
	var detail string
	if err := e.pl.QueryRow(context.Background(), `SELECT detail::text FROM audit_events WHERE action = 'task.secret.set'`).Scan(&detail); err != nil {
		t.Fatal(err)
	}
	unseen(t, detail, value)
}

func TestTareasSecretosSoloQuienAdministra(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	u, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "bea", DisplayName: "Bea"})
	if err != nil {
		t.Fatal(err)
	}
	org, err := e.q.GetOrgBySlug(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: u.ID, Role: "reader"}); err != nil {
		t.Fatal(err)
	}
	p, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: org.ID, ProjectID: p.ID, UserID: &u.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	e.sessionFor(t, u.ID)
	expect(t, e.get(t, "/equipo/jig/tareas"), 200)
	expect(t, e.get(t, "/equipo/jig/tareas/secretos"), 403)
	expect(t, e.postForm(t, "/equipo/jig/tareas/secretos", url.Values{"nombre": {"TOKEN"}, "secreto": {"valor-de-prueba"}}), 403)
}

// colaFalsa es la parte de tareas del jigd de juguete: una tarea `revisar` sin secretos y su cola.
type colaFalsa struct {
	submits int
	full    bool
}

func (c *colaFalsa) hook(op string, _ map[string]any) (any, *jigd.Error, bool) {
	switch op {
	case "task_list":
		return map[string]any{"tx": 3, "tasks": []any{map[string]any{"name": "revisar", "table": map[string]any{"run": "true"}}}}, nil, true
	case "job_submit":
		c.submits++
		if c.full {
			return nil, &jigd.Error{Code: "QuotaExceeded", Message: "tope 20", Details: json.RawMessage(`{"reason":"jobs_waiting_per_project"}`)}, true
		}
		return map[string]any{"job_id": "j1"}, nil, true
	case "job_status":
		return map[string]any{"state": "queued"}, nil, true
	}
	return nil, nil, false
}

func taskRows(t *testing.T, e *env, where string) (n int) {
	t.Helper()
	if err := e.pl.QueryRow(context.Background(), `SELECT count(*) FROM task_runs WHERE `+where).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// Con la instalación cerrada (JIGHUB_PROJECT_CREATION=admin) quien no puede entrar cambios no encola nada; a quien sí puede, jighub
// le encola como tarea suya.
func TestTareasEjecutarConLaInstalacionCerrada(t *testing.T) {
	t.Cleanup(func() { authz.RestrictCode(nil) })
	e := newEnv(t, func(c *config.Config) { c.ProjectCreation = "admin" })
	cola := &colaFalsa{}
	lastJigd.mu.Lock()
	lastJigd.hook = cola.hook
	lastJigd.mu.Unlock()
	e.login(t) // ana
	ctx := context.Background()
	ana := mustUser(t, e, "ana")
	if _, err := e.pl.Exec(ctx, `UPDATE users SET is_instance_admin = true WHERE id = $1`, ana.ID); err != nil {
		t.Fatal(err)
	}
	// bob es dueño de la organización y no administra la instalación.
	org, err := e.q.GetOrgBySlug(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	bob, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "bob", DisplayName: "Bob"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: bob.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	form := url.Values{"task": {"revisar"}, "tx": {"3"}}

	anaCookie := e.cookie
	e.sessionFor(t, bob.ID)
	expect(t, e.postForm(t, "/equipo/jig/tareas/ejecutar", form), 303)
	if n := taskRows(t, e, "true"); n != 0 || cola.submits != 0 {
		t.Fatalf("sin permiso se encoló: %d ejecuciones, %d envíos", n, cola.submits)
	}

	// Aunque el contexto no nombre a nadie, lo que jighub ya autorizó sale como suyo.
	p, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	req := tasks.Request{Project: p, Actor: authz.ActorOf(mustUser(t, e, "ana")), Name: "ana", Task: "revisar", Tx: 3}
	run, err := e.srv.TaskRuns().Run(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if n := taskRows(t, e, "state = 'queued' AND job_id = 'j1'"); n != 1 || cola.submits != 1 {
		t.Fatalf("no se encoló: %d, %d envíos (%s)", n, cola.submits, run.ID)
	}
	req.Actor = authz.ActorOf(bob)
	if _, err := e.srv.TaskRuns().Run(ctx, req); err == nil || cola.submits != 1 {
		t.Fatalf("bob encoló sin poder: %v, %d envíos", err, cola.submits)
	}

	e.cookie = anaCookie
	expect(t, e.postForm(t, "/equipo/jig/tareas/ejecutar", form), 303)
	if n := taskRows(t, e, "job_id = 'j1'"); n != 2 || cola.submits != 2 {
		t.Fatalf("quien administra la instalación no pudo: %d, %d envíos", n, cola.submits)
	}
}

// La cola llena de jig no es un fallo de la ejecución: se queda esperando y se vuelve a enviar.
func TestTareasColaLlenaSeReintenta(t *testing.T) {
	e := newEnv(t)
	cola := &colaFalsa{full: true}
	lastJigd.mu.Lock()
	lastJigd.hook = cola.hook
	lastJigd.mu.Unlock()
	e.login(t)
	w := e.postForm(t, "/equipo/jig/tareas/ejecutar", url.Values{"task": {"revisar"}, "tx": {"3"}})
	expect(t, w, 303)
	if n := taskRows(t, e, "state = 'queued' AND job_id = '' AND detail = ''"); n != 1 || cola.submits != 1 {
		t.Fatalf("no quedó esperando: %d, %d envíos", n, cola.submits)
	}
	page := expect(t, e.get(t, w.Header().Get("Location")), 200, "Todavía no está en la cola de jig")
	unseen(t, page, "No queda espacio")

	lastJigd.mu.Lock()
	cola.full = false
	lastJigd.mu.Unlock()
	ctx := context.Background()
	if _, err := e.pl.Exec(ctx, `UPDATE task_runs SET dispatched_at = now() - interval '1 hour', checked_at = NULL`); err != nil {
		t.Fatal(err)
	}
	if err := e.srv.TaskRuns().Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if n := taskRows(t, e, "state = 'queued' AND job_id = 'j1'"); n != 1 {
		t.Fatalf("no se volvió a enviar: %d envíos", cola.submits)
	}
}
