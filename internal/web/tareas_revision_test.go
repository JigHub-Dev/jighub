package web_test

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/tasks"
)

// tareasFalsas es un jigd de juguete con tareas, troncos y cola. Sus campos se cambian con lastJigd.mu tomado (con).
type tareasFalsas struct {
	tip, green uint64
	defs       map[uint64]map[string]any // @N → tabla de la tarea `revisar`
	state      string                    // lo que contesta job_status
	jobs       map[string]string         // clave → id
	needs      map[string]string         // clave → etiquetas: jig compara la petición y contesta Conflict si cambian
	lost       bool                      // el siguiente job_submit no llega a jig
	submits    []string                  // claves enviadas
	cancels    []string                  // ids cancelados
	fail       *jigd.Error               // contesta el siguiente job_submit (el trabajo queda en jig igual)
	onSubmit   func()
	otras      map[string]map[string]any // más tareas, además de `revisar`, iguales en todos los @N
	salidas    map[string]int            // id de trabajo → código con el que ya terminó
	changed    []string                  // archivos que contesta `diff` entre cualquier par de @N distintos
	estados    map[string]string         // id de trabajo → lo que contesta job_status, si no es `state`
	maquina    string                    // quién dice jig que tiene los trabajos
}

func (f *tareasFalsas) hook(op string, args map[string]any) (any, *jigd.Error, bool) {
	switch op {
	case "project_info":
		return map[string]any{}, nil, true
	case "log": // nada revertido
		return map[string]any{"records": []any{}}, nil, true
	case "diff":
		files := []any{}
		for _, p := range f.changed {
			files = append(files, map[string]any{"path": p, "op": "modify"})
		}
		return map[string]any{"files": files}, nil, true
	case "trunks":
		trunk := map[string]any{"name": "principal", "tip": f.tip}
		if f.green > 0 {
			trunk["green"] = f.green
		}
		return map[string]any{"trunks": []any{trunk}}, nil, true
	case "task_list":
		tx := f.tip
		if n, ok := args["tx"].(float64); ok {
			tx = uint64(n)
		}
		table := f.defs[tx]
		if table == nil {
			table = f.defs[0]
		}
		list := []any{map[string]any{"name": "revisar", "table": table}}
		for name, other := range f.otras {
			list = append(list, map[string]any{"name": name, "table": other})
		}
		return map[string]any{"tx": tx, "tasks": list}, nil, true
	case "job_submit":
		key := args["key"].(string)
		f.submits = append(f.submits, key)
		if f.lost {
			f.lost = false
			return nil, &jigd.Error{Code: "Internal", Message: "no llegó"}, true
		}
		needs := fmt.Sprint(args["needs"])
		if f.jobs[key] == "" {
			f.jobs[key], f.needs[key] = "j"+strconv.Itoa(len(f.jobs)+1), needs
		} else if f.needs[key] != needs {
			return nil, &jigd.Error{Code: "Conflict", Message: "esa 'key' ya es de otra petición"}, true
		}
		if f.onSubmit != nil {
			f.onSubmit()
		}
		if e := f.fail; e != nil {
			f.fail = nil
			return nil, e, true
		}
		return map[string]any{"job_id": f.jobs[key]}, nil, true
	case "job_status":
		if code, ok := f.salidas[fmt.Sprint(args["job_id"])]; ok {
			return map[string]any{"state": "done", "exit_code": code}, nil, true
		}
		state := f.state
		if s := f.estados[fmt.Sprint(args["job_id"])]; s != "" {
			state = s
		}
		return map[string]any{"state": state, "runner": f.maquina}, nil, true
	case "job_cancel":
		f.cancels = append(f.cancels, args["job_id"].(string))
		return map[string]any{}, nil, true
	}
	return nil, nil, false
}

type revision struct {
	*env
	t    *testing.T
	jig  *tareasFalsas
	ctx  context.Context
	ana  store.User
	proj store.Project
}

func newRevision(t *testing.T, table map[string]any) *revision {
	t.Helper()
	e := newEnv(t)
	f := &tareasFalsas{tip: 3, state: "queued", jobs: map[string]string{}, needs: map[string]string{}, defs: map[uint64]map[string]any{0: table},
		otras: map[string]map[string]any{}, salidas: map[string]int{}, estados: map[string]string{}}
	lastJigd.mu.Lock()
	lastJigd.hook = f.hook
	lastJigd.mu.Unlock()
	e.login(t)
	r := &revision{env: e, t: t, jig: f, ctx: context.Background(), ana: mustUser(t, e, "ana")}
	r.reload()
	return r
}

func (r *revision) reload() {
	r.t.Helper()
	org, err := r.q.GetOrgBySlug(r.ctx, "equipo")
	if err != nil {
		r.t.Fatal(err)
	}
	if r.proj, err = r.q.GetProject(r.ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"}); err != nil {
		r.t.Fatal(err)
	}
}

func (r *revision) con(fn func()) {
	lastJigd.mu.Lock()
	defer lastJigd.mu.Unlock()
	fn()
}

func (r *revision) trigger() {
	r.t.Helper()
	if err := r.srv.TaskRuns().Trigger(authz.AsSystem(r.ctx), r.proj, time.Now()); err != nil {
		r.t.Fatal(err)
	}
}

// tick es una vuelta del reloj, sin esperar entre preguntas a jig.
func (r *revision) tick() {
	r.t.Helper()
	r.sql(r.t, `UPDATE task_runs SET checked_at = NULL, dispatched_at = dispatched_at - interval '1 hour'`)
	if err := r.srv.TaskRuns().Tick(r.ctx); err != nil {
		r.t.Fatal(err)
	}
}

var huellaRe = regexp.MustCompile(`name="huella" value="([0-9a-f]+)"`)

func (r *revision) aceptar() {
	r.t.Helper()
	page := body(r.get(r.t, "/equipo/jig/tareas"))
	m := huellaRe.FindStringSubmatch(page)
	if m == nil {
		r.t.Fatalf("la pantalla no ofrece aceptar: %s", page)
	}
	expect(r.t, r.postForm(r.t, "/equipo/jig/tareas/aceptar", url.Values{"tarea": {"revisar"}, "huella": {m[1]}, "tx": {strconv.FormatUint(r.jig.tip, 10)}}), 303)
	if n := r.cuenta(r.t, `SELECT count(*) FROM task_accepts`); n != 1 {
		r.t.Fatalf("no se aceptó: %d", n)
	}
}

func (r *revision) ejecutar(u store.User, tx uint64) (store.TaskRun, error) {
	return r.srv.TaskRuns().Run(r.ctx, tasks.Request{Project: r.proj, Actor: authz.ActorOf(u), Name: u.Handle, Task: "revisar", Tx: tx})
}

func (r *revision) run(id uuid.UUID) store.TaskRun {
	r.t.Helper()
	run, err := r.q.GetTaskRun(r.ctx, id)
	if err != nil {
		r.t.Fatal(err)
	}
	return run
}

// colaboradora entra en el proyecto pudiendo entrar cambios, sin administrarlo.
func (r *revision) colaboradora() store.User {
	r.t.Helper()
	u, err := r.q.CreateUser(r.ctx, store.CreateUserParams{Handle: "bea", DisplayName: "Bea"})
	if err != nil {
		r.t.Fatal(err)
	}
	if err := r.q.AddOrgMember(r.ctx, store.AddOrgMemberParams{OrgID: r.proj.OrgID, UserID: u.ID, Role: "reader"}); err != nil {
		r.t.Fatal(err)
	}
	if err := r.q.SetProjectUserRole(r.ctx, store.SetProjectUserRoleParams{OrgID: r.proj.OrgID, ProjectID: r.proj.ID, UserID: &u.ID, Role: "contributor"}); err != nil {
		r.t.Fatal(err)
	}
	return u
}

// (1) El registro solo avanza: repetir o solapar trozos no llena la base.
func TestTareasRegistroSoloAvanza(t *testing.T) {
	r := newRevision(t, map[string]any{"run": "true"})
	run, err := r.ejecutar(r.ana, 3)
	if err != nil {
		t.Fatal(err)
	}
	chunk := make([]byte, tasks.MaxLogChunk)
	for i := range chunk {
		chunk[i] = 'x'
	}
	send := func(offset int64) bool {
		t.Helper()
		stop, err := r.srv.TaskRuns().AppendLog(r.ctx, tasks.Box{Project: r.proj, Run: r.run(run.ID)}, offset, chunk)
		if err != nil {
			t.Fatal(err)
		}
		return stop
	}
	const stored = `SELECT COALESCE(sum(octet_length(data)), 0) FROM task_run_log`
	for offset := range 50 { // el ataque: offset 0, 1, 2…
		send(int64(offset))
	}
	if n := r.cuenta(t, stored); n != tasks.MaxLogChunk {
		t.Fatalf("los trozos solapados entraron: %d bytes", n)
	}
	for i := 1; i < 90; i++ {
		if send(int64(i) * tasks.MaxLogChunk) {
			t.Fatalf("paró antes de tiempo en %d", i)
		}
	}
	if n := r.cuenta(t, stored); n > 4<<20+2*tasks.MaxLogChunk {
		t.Fatalf("se guardan %d bytes", n)
	}
	for _, offset := range []int64{-1, 1 << 30, 1<<63 - 1} {
		if !send(offset) {
			t.Fatalf("offset %d: no dijo que parara", offset)
		}
	}
	r.sql(t, `UPDATE task_runs SET log_chunks = 40000`)
	if !send(1 << 29) {
		t.Fatal("pasado el tope de trozos no dijo que parara")
	}
	// El registro y los archivos cuentan contra el espacio.
	got, err := r.q.SumStoredFileBytes(r.ctx, store.SumStoredFileBytesParams{OrgIds: []uuid.UUID{r.proj.OrgID}})
	if err != nil {
		t.Fatal(err)
	}
	if got.TaskFiles != int64(r.cuenta(t, stored)) {
		t.Fatalf("el registro no cuenta en el espacio: %d", got.TaskFiles)
	}
}

// (2) Nada corre solo sin que alguien que administra acepte la definición, use secretos o no.
func TestTareasAutomaticaPideAceptacion(t *testing.T) {
	r := newRevision(t, map[string]any{"run": "true", "on": []any{"land"}})
	r.trigger()
	if n := taskRows(t, r.env, "true"); n != 0 || len(r.jig.submits) != 0 {
		t.Fatalf("corrió sin aceptación: %d", n)
	}
	expect(t, r.get(t, "/equipo/jig/tareas"), 200, "Corre sola: no se lanza hasta que")
	r.aceptar()
	r.trigger()
	if n := taskRows(t, r.env, "trigger_kind = 'land' AND job_id = 'j1'"); n != 1 {
		t.Fatalf("aceptada y no corrió: %d", n)
	}
	// Retirar la aceptación corta la que esperaba.
	expect(t, r.postForm(t, "/equipo/jig/tareas/retirar", url.Values{"tarea": {"revisar"}}), 303)
	r.tick()
	if n := taskRows(t, r.env, "state = 'canceled'"); n != 1 || !slices.Contains(r.jig.cancels, "j1") {
		t.Fatalf("siguió en cola: %d, %v", n, r.jig.cancels)
	}
}

// (3) Sobre un @N con otra definición solo ejecuta quien administra; una versión sobre él no la resucita.
func TestTareasDefinicionAntigua(t *testing.T) {
	r := newRevision(t, map[string]any{"run": "true", "on": []any{"release"}})
	r.con(func() { r.jig.defs[2] = map[string]any{"run": "rm -rf .", "on": []any{"release"}} })
	bea := r.colaboradora()
	if _, err := r.ejecutar(bea, 2); err == nil || taskRows(t, r.env, "true") != 0 {
		t.Fatalf("una colaboradora ejecutó la definición antigua: %v", err)
	}
	if _, err := r.ejecutar(bea, 1); err != nil { // otro @N con la misma definición que la punta
		t.Fatal(err)
	}
	if _, err := r.ejecutar(r.ana, 2); err != nil {
		t.Fatal(err)
	}
	r.aceptar()
	release := func(tag string, tx int) {
		r.sql(t, `INSERT INTO releases (org_id, project_id, tag, tx, title, state, created_by, published_at)
			VALUES ($1, $2, $3, $4, 'v', 'published', 'ana', now())`, r.proj.OrgID, r.proj.ID, tag, tx)
		r.trigger()
	}
	release("v1", 2)
	if n := taskRows(t, r.env, "trigger_kind = 'release'"); n != 0 {
		t.Fatalf("la versión sobre el @N viejo corrió: %d", n)
	}
	release("v2", 1)
	if n := taskRows(t, r.env, "trigger_kind = 'release' AND tx = 1"); n != 1 {
		t.Fatalf("la versión normal no corrió: %d", n)
	}
}

// (4) Cancelar mientras se envía no deja el trabajo vivo en jig.
func TestTareasCancelarMientrasSeEnvia(t *testing.T) {
	for name, set := range map[string]string{
		"pedida":    `UPDATE task_runs SET cancel_at = now()`,
		"terminada": `UPDATE task_runs SET state = 'canceled', cancel_at = now(), finished_at = now()`,
		"borrada":   `DELETE FROM task_runs`,
	} {
		t.Run(name, func(t *testing.T) {
			r := newRevision(t, map[string]any{"run": "true"})
			r.con(func() { r.jig.onSubmit = func() { r.sql(t, set) } })
			if _, err := r.ejecutar(r.ana, 3); err != nil && name != "borrada" { // borrada: ya no hay qué devolver
				t.Fatal(err)
			}
			if !slices.Contains(r.jig.cancels, "j1") {
				t.Fatalf("el trabajo quedó vivo: %v", r.jig.cancels)
			}
		})
	}
}

// (4) Sin id se reenvía con la misma clave antes de cerrar, y lo que jig no tenía nace sin quien lo tome.
func TestTareasCancelarSinIdReenvia(t *testing.T) {
	for name, arrived := range map[string]bool{"se perdió la respuesta": true, "no llegó": false} {
		t.Run(name, func(t *testing.T) {
			r := newRevision(t, map[string]any{"run": "true"})
			r.con(func() {
				if arrived {
					r.jig.fail = &jigd.Error{Code: "Internal", Message: "se cortó"}
				} else {
					r.jig.lost = true
				}
			})
			_, _ = r.ejecutar(r.ana, 3)
			var id uuid.UUID
			if err := r.pl.QueryRow(r.ctx, `SELECT id FROM task_runs WHERE job_id = '' AND state = 'queued'`).Scan(&id); err != nil {
				t.Fatal(err)
			}
			if err := r.srv.TaskRuns().Cancel(r.ctx, r.proj, authz.ActorOf(r.ana), "127.0.0.1", id); err != nil {
				t.Fatal(err)
			}
			if len(r.jig.jobs) != 1 || !slices.Contains(r.jig.cancels, "j1") {
				t.Fatalf("trabajos %v, cancelaciones %v", r.jig.jobs, r.jig.cancels)
			}
			// Un trabajo creado por el reenvío lleva la etiqueta que nadie anuncia.
			tag := "jighub-retirada-" + id.String()
			if tagged := strings.Contains(r.jig.needs[id.String()], tag); tagged == arrived || len(tag) > 64 {
				t.Fatalf("etiquetas %q (llegó: %v)", r.jig.needs[id.String()], arrived)
			}
			if run := r.run(id); run.State != tasks.RunCanceled {
				t.Fatalf("estado %s", run.State)
			}
		})
	}
}

// (5) Archivado: no se envía ni se entrega nada, y lo vivo se puede cancelar.
func TestTareasProyectoArchivado(t *testing.T) {
	r := newRevision(t, map[string]any{"run": "true"})
	sent, err := r.ejecutar(r.ana, 3)
	if err != nil {
		t.Fatal(err)
	}
	r.con(func() {
		r.jig.fail = &jigd.Error{Code: "QuotaExceeded", Message: "tope", Details: []byte(`{"reason":"jobs_waiting_per_project"}`)}
	})
	waiting, err := r.ejecutar(r.ana, 3)
	if err != nil {
		t.Fatal(err)
	}
	r.sql(t, `UPDATE projects SET archived_at = now() WHERE id = $1`, r.proj.ID)
	r.reload()
	if _, err := r.ejecutar(r.ana, 3); err == nil {
		t.Fatal("se ejecutó en un proyecto archivado")
	}
	expect(t, r.postForm(t, "/equipo/jig/tareas/ejecuciones/"+sent.ID.String()+"/cancelar", url.Values{}), 303)
	if !slices.Contains(r.jig.cancels, "j1") {
		t.Fatalf("no se canceló: %v", r.jig.cancels)
	}
	r.con(func() { r.jig.state = "canceled" })
	r.tick()
	if n := taskRows(t, r.env, "state = 'canceled'"); n != 2 {
		t.Fatalf("quedan vivas: %d canceladas (%s, %s)", n, r.run(sent.ID).State, r.run(waiting.ID).State)
	}
}

// (6) Borrar las ejecuciones (a los 90 días o a mano) no vuelve a lanzar lo que ya corrió.
func TestTareasLoViejoNoSeRepite(t *testing.T) {
	r := newRevision(t, map[string]any{"run": "true", "on": []any{"land", "green", "release"}})
	r.aceptar()
	r.sql(t, `INSERT INTO releases (org_id, project_id, tag, tx, title, state, created_by, published_at)
		VALUES ($1, $2, 'v1', 3, 'v', 'published', 'ana', now())`, r.proj.OrgID, r.proj.ID)
	r.trigger()
	n := taskRows(t, r.env, "true")
	if n != 2 {
		t.Fatalf("land y versión: %d", n)
	}
	// on = [land, green]: el verde que llega al mismo @N no la repite.
	r.con(func() { r.jig.green = 3 })
	r.trigger()
	if got := taskRows(t, r.env, "true"); got != n {
		t.Fatalf("el verde la repitió: %d", got)
	}
	r.sql(t, `UPDATE task_runs SET state = 'ok', finished_at = now(), created_at = now() - interval '91 days'`)
	if err := r.srv.TaskRuns().Clean(r.ctx); err != nil {
		t.Fatal(err)
	}
	if got := taskRows(t, r.env, "true"); got != 0 {
		t.Fatalf("no se borraron: %d", got)
	}
	r.trigger()
	if got := taskRows(t, r.env, "true"); got != 0 {
		t.Fatalf("se volvió a lanzar sola: %d", got)
	}
}

// Una tarea que entra cambios y se dispara a sí misma se frena.
func TestTareasFrenoDeLoAutomatico(t *testing.T) {
	r := newRevision(t, map[string]any{"run": "true", "on": []any{"land"}})
	r.aceptar()
	for i := range 30 {
		r.con(func() { r.jig.tip = uint64(10 + i) })
		r.trigger()
		r.sql(t, `UPDATE task_runs SET state = 'ok', started_at = now(), finished_at = now() WHERE state IN ('queued', 'running')`)
	}
	if n := taskRows(t, r.env, "true"); n != 12 {
		t.Fatalf("corrió %d veces en una hora", n)
	}
}

// Quien lanzó a mano y pierde el permiso ya no la corre.
func TestTareasManualSinPermisoNoSigue(t *testing.T) {
	r := newRevision(t, map[string]any{"run": "true"})
	bea := r.colaboradora()
	if _, err := r.ejecutar(bea, 3); err != nil {
		t.Fatal(err)
	}
	r.tick()
	if n := taskRows(t, r.env, "state = 'queued'"); n != 1 {
		t.Fatalf("con permiso se cortó: %d", n)
	}
	r.sql(t, `DELETE FROM project_roles WHERE user_id = $1`, bea.ID)
	r.tick()
	if n := taskRows(t, r.env, "state = 'canceled' AND detail = 'Quien la lanzó ya no puede ejecutarla.'"); n != 1 || !slices.Contains(r.jig.cancels, "j1") {
		t.Fatalf("siguió en cola: %d, %v", n, r.jig.cancels)
	}
}

// La regla del @N con otra definición también vale para lo que espera.
func TestTareasDefinicionCambiaMientrasEspera(t *testing.T) {
	r := newRevision(t, map[string]any{"run": "true"})
	bea := r.colaboradora()
	suya, err := r.ejecutar(bea, 3)
	if err != nil {
		t.Fatal(err)
	}
	deAdmin, err := r.ejecutar(r.ana, 3)
	if err != nil {
		t.Fatal(err)
	}
	r.con(func() {
		r.jig.defs[3], r.jig.tip = r.jig.defs[0], 4
		r.jig.defs[4] = map[string]any{"run": "false"}
	})
	r.tick()
	if got := r.run(suya.ID).State; got != tasks.RunCanceled {
		t.Fatalf("siguió esperando la definición anterior: %s", got)
	}
	if got := r.run(deAdmin.ID).State; got != tasks.RunQueued {
		t.Fatalf("la de quien administra se cortó: %s", got)
	}
}

// Lo entregado se sigue tapando aunque el secreto cambie a mitad.
func TestTareasSecretoCambiadoSeSigueTapando(t *testing.T) {
	r := newRevision(t, map[string]any{"run": "true", "secrets": []any{"TOKEN"}})
	const old = "clave-vieja-de-prueba"
	guardar := func(v string) {
		expect(t, r.postForm(t, "/equipo/jig/tareas/secretos", url.Values{"nombre": {"TOKEN"}, "secreto": {v}}), 303)
	}
	guardar(old)
	r.aceptar()
	var runner uuid.UUID
	if err := r.pl.QueryRow(r.ctx, `INSERT INTO runners (org_id, owner_user_id, name, jkt, public_jwk) VALUES ($1, $2, 'r', 'jkt', '{}') RETURNING id`,
		r.proj.OrgID, r.ana.ID).Scan(&runner); err != nil {
		t.Fatal(err)
	}
	r.sql(t, `INSERT INTO runner_projects (org_id, project_id, runner_id) VALUES ($1, $2, $3)`, r.proj.OrgID, r.proj.ID, runner)
	r.sql(t, `INSERT INTO task_secret_runners (org_id, project_id, runner_id) VALUES ($1, $2, $3)`, r.proj.OrgID, r.proj.ID, runner)
	run, err := r.ejecutar(r.ana, 3)
	if err != nil {
		t.Fatal(err)
	}
	env, err := r.srv.TaskRuns().TakeSecrets(r.ctx, tasks.Box{Project: r.proj, Run: r.run(run.ID), Runner: store.Runner{ID: runner}}, "127.0.0.1")
	if err != nil || env["TOKEN"] != old {
		t.Fatalf("no se entregó: %v %v", env, err)
	}
	guardar("clave-nueva-de-prueba")
	box := tasks.Box{Project: r.proj, Run: r.run(run.ID)}
	if _, err := r.srv.TaskRuns().AppendLog(r.ctx, box, 0, []byte("sale "+old+"\n")); err != nil {
		t.Fatal(err)
	}
	log, _, err := r.srv.TaskRuns().LogTail(r.ctx, r.run(run.ID), 1<<10)
	if err != nil {
		t.Fatal(err)
	}
	unseen(t, log, old)
	unseen(t, string(box.Run.Delivered), old)
}

// El registro llega en trozos y se tapa también cuando el corte cae a mitad de un valor.
func TestTareasRegistroTapadoEntreTrozos(t *testing.T) {
	r := newRevision(t, map[string]any{"run": "true", "secrets": []any{"TOKEN"}})
	const valor = "partido-entre-dos-trozos-de-prueba"
	expect(t, r.postForm(t, "/equipo/jig/tareas/secretos", url.Values{"nombre": {"TOKEN"}, "secreto": {valor}}), 303)
	r.aceptar()
	// En cada caso, los trozos en que se parte el valor y lo que de él no puede quedar en ninguno.
	for _, cortes := range [][]int{{3}, {19}, {len(valor) - 3}, {10, 25}} {
		run, err := r.ejecutar(r.ana, 3)
		if err != nil {
			t.Fatal(err)
		}
		box := tasks.Box{Project: r.proj, Run: r.run(run.ID)}
		var piezas []string
		desde := 0
		for _, c := range append(cortes, len(valor)) {
			piezas = append(piezas, valor[desde:c])
			desde = c
		}
		var offset int64
		for i, p := range piezas {
			if i == 0 {
				p = "antes " + p
			}
			if i == len(piezas)-1 {
				p += " después\n"
			}
			if _, err := r.srv.TaskRuns().AppendLog(r.ctx, box, offset, []byte(p)); err != nil {
				t.Fatal(err)
			}
			offset += int64(len(p))
		}
		log, _, err := r.srv.TaskRuns().LogTail(r.ctx, r.run(run.ID), 1<<10)
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range piezas {
			if len(p) >= 3 && strings.Contains(log, p) {
				t.Fatalf("cortes %v: queda %q en %q", cortes, p, log)
			}
		}
		if !strings.HasPrefix(log, "antes ***") || !strings.HasSuffix(log, "*** después\n") {
			t.Fatalf("cortes %v: se tapó de más o de menos: %q", cortes, log)
		}
	}
}

// (8) y (9) El nombre se va con la cuenta, y quien administra borra una ejecución con lo que dejó.
func TestTareasBorrarYBaja(t *testing.T) {
	r := newRevision(t, map[string]any{"run": "true"})
	bea := r.colaboradora()
	run, err := r.ejecutar(bea, 3)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.q.BajaFirmas(r.ctx, store.BajaFirmasParams{Nuevo: "cuenta borrada", UserID: bea.ID}); err != nil {
		t.Fatal(err)
	}
	if got := r.run(run.ID).ActorName; got != "cuenta borrada" {
		t.Fatalf("el nombre sigue: %q", got)
	}
	del := "/equipo/jig/tareas/ejecuciones/" + run.ID.String() + "/borrar"
	expect(t, r.postForm(t, del, url.Values{}), 303) // viva: no se borra
	if n := taskRows(t, r.env, "true"); n != 1 {
		t.Fatal("se borró una ejecución viva")
	}
	r.sql(t, `UPDATE task_runs SET state = 'ok', finished_at = now()`)
	r.sql(t, `INSERT INTO task_run_log (org_id, run_id, pos, data) VALUES ($1, $2, 0, 'x')`, r.proj.OrgID, run.ID)
	dir := filepath.Join(r.srv.TaskRuns().DataDir, "runs", r.proj.ID.String(), run.ID.String())
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	ana := r.cookie
	r.sessionFor(t, bea.ID)
	r.postForm(t, del, url.Values{})
	if n := taskRows(t, r.env, "true"); n != 1 {
		t.Fatal("la borró quien no administra")
	}
	r.cookie = ana
	r.sql(t, `UPDATE projects SET archived_at = now() WHERE id = $1`, r.proj.ID)
	expect(t, r.get(t, "/equipo/jig/tareas/ejecuciones/"+run.ID.String()), 200, "Borrar esta ejecución")
	expect(t, r.postForm(t, del, url.Values{}), 303)
	if n := taskRows(t, r.env, "true") + r.cuenta(t, `SELECT count(*) FROM task_run_log`); n != 0 {
		t.Fatalf("quedan %d filas", n)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("quedan los archivos: %v", err)
	}
	if n := r.cuenta(t, `SELECT count(*) FROM audit_events WHERE action = 'task.run.deleted'`); n != 1 {
		t.Fatalf("sin auditar: %d", n)
	}
}

// (9) Borrar un proyecto se lleva del disco lo que dejaron sus ejecuciones.
func TestTareasBorrarProyectoQuitaSusArchivos(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	e.withOnboarding(t)
	if w := e.cpost(t, "/nuevo", url.Values{"org": {"equipo"}, "nombre": {"borrable"}, "visibilidad": {"private"}}); w.Code != 303 {
		t.Fatalf("crear: %d", w.Code)
	}
	org, err := e.q.GetOrgBySlug(context.Background(), "equipo")
	if err != nil {
		t.Fatal(err)
	}
	p, err := e.q.GetProject(context.Background(), store.GetProjectParams{OrgID: org.ID, Slug: "borrable"})
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(e.srv.TaskRuns().DataDir, "runs", p.ID.String())
	if err := os.MkdirAll(filepath.Join(dir, uuid.NewString()), 0o700); err != nil {
		t.Fatal(err)
	}
	expect(t, e.cpost(t, "/equipo/borrable/ajustes/borrar", url.Values{"confirmar": {"borrable"}}), 303)
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("quedan los archivos: %v", err)
	}
}

// Con el dueño sin espacio no se guarda más registro, y la ejecución dice por qué.
func TestTareasRegistroSinEspacio(t *testing.T) {
	r := newRevision(t, map[string]any{"run": "true"})
	run, err := r.ejecutar(r.ana, 3)
	if err != nil {
		t.Fatal(err)
	}
	r.sql(t, `INSERT INTO project_storage (project_id, owner_full) VALUES ($1, true)
		ON CONFLICT (project_id) DO UPDATE SET owner_full = true`, r.proj.ID)
	stop, err := r.srv.TaskRuns().AppendLog(r.ctx, tasks.Box{Project: r.proj, Run: r.run(run.ID)}, 0, []byte("hola\n"))
	if err != nil || !stop {
		t.Fatalf("siguió pidiendo registro: %v %v", stop, err)
	}
	if n := r.cuenta(t, `SELECT count(*) FROM task_run_log`); n != 0 {
		t.Fatalf("guardó registro sin espacio: %d", n)
	}
	if d := r.run(run.ID).Detail; !strings.Contains(d, "no tiene espacio") {
		t.Fatalf("no dice por qué: %q", d)
	}
}
