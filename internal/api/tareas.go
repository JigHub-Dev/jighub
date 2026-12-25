package api

// Tareas en runners (docs/diseno/TAREAS-EN-RUNNERS.md): las tareas, sus ejecuciones, registros y archivos, y lanzarlas, repetirlas
// y cancelarlas. Las ejecuciones son, como en la web (web/ejecuciones.go), de los miembros del proyecto, también en uno público.
// El registro ya llega con los secretos tapados. Con un token no se lanza nada con secretos ni nada que quien administra no haya
// aceptado, y siempre sobre la punta: quien llama no elige qué se ejecuta (lo decide internal/tasks).

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"mime"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/store"
	"jighub/internal/tasks"
)

// taskLogInJSON es cuánto del final del registro va con la ejecución; entero se pide en /log.
const taskLogInJSON = 128 << 10

type taskRunJSON struct {
	ID   string `json:"id"`
	Task string `json:"task"`
	Tx   uint64 `json:"tx"`
	// State: queued, running, ok, failed, canceled, expired o lost.
	State string `json:"state"`
	// Trigger: manual, repeat, land, green, release o schedule.
	Trigger     string            `json:"trigger"`
	By          string            `json:"by,omitempty"`
	Runner      string            `json:"runner,omitempty"`
	Params      map[string]string `json:"params"`
	UsesSecrets bool              `json:"uses_secrets"`
	Environment string            `json:"environment,omitempty"`
	// Concurrency es su grupo: en él solo una corre a la vez.
	Concurrency string     `json:"concurrency,omitempty"`
	Needs       []string   `json:"needs,omitempty"`
	Canceling   bool       `json:"canceling,omitempty"`
	ExitCode    *int32     `json:"exit_code,omitempty"`
	TimedOut    bool       `json:"timed_out,omitempty"`
	DurationMs  *int64     `json:"duration_ms,omitempty"`
	Detail      string     `json:"detail,omitempty"`
	CreatedAt   time.Time  `json:"created_at"`
	StartedAt   *time.Time `json:"started_at,omitempty"`
	FinishedAt  *time.Time `json:"finished_at,omitempty"`
	URL         string     `json:"url"`
}

type taskRunFileJSON struct {
	ID     string `json:"id"`
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

type taskRunDetailJSON struct {
	Run taskRunJSON `json:"run"`
	// Waiting dice por qué no arranca, mientras está en espera (maquinas_estado.go).
	Waiting *taskWaitJSON `json:"waiting,omitempty"`
	// Diagnosis es por qué pudo fallar la que falló o perdió la máquina.
	Diagnosis *taskDiagnosisJSON `json:"diagnosis,omitempty"`
	// Log es el final del registro; LogCut dice que hay más antes.
	Log    string            `json:"log"`
	LogCut bool              `json:"log_cut"`
	Files  []taskRunFileJSON `json:"files"`
}

type taskDiagnosisJSON struct {
	// LastOKRun es la última buena anterior de la misma tarea con los mismos parámetros; sin ella, no queda ninguna guardada.
	LastOKRun string     `json:"last_ok_run,omitempty"`
	LastOKTx  uint64     `json:"last_ok_tx,omitempty"`
	LastOKAt  *time.Time `json:"last_ok_at,omitempty"`
	// CompareURL enseña lo que cambió entre aquella y esta; solo si el código avanzó.
	CompareURL string `json:"compare_url,omitempty"`
	// MachineFailures son las seguidas sin una buena que llevaba la máquina en este proyecto, de tareas distintas; sin él, nada raro.
	MachineFailures int `json:"machine_failures,omitempty"`
	// Summary es lo mismo en frases.
	Summary []string `json:"summary"`
}

type taskParamJSON struct {
	Name    string   `json:"name"`
	Default string   `json:"default"`
	Options []string `json:"options,omitempty"`
}

type taskJSON struct {
	Name     string          `json:"name"`
	Run      string          `json:"run"`
	RunsOn   []string        `json:"runs_on,omitempty"`
	TimeoutS int             `json:"timeout_s"`
	Files    []string        `json:"files,omitempty"`
	Secrets  []string        `json:"secrets,omitempty"`
	On       []string        `json:"on,omitempty"`
	At       string          `json:"at,omitempty"`
	Days     []string        `json:"days,omitempty"`
	Params   []taskParamJSON `json:"params"`
	Problem  string          `json:"problem,omitempty"`
	// Accepted: quien administra aceptó la definición tal como está.
	Accepted bool `json:"accepted"`
	// CanRun: se puede lanzar ahora con este token.
	CanRun bool `json:"can_run"`
	// Environment es el entorno en el que la tarea dice que despliega.
	Environment string `json:"environment,omitempty"`
	// Waiting dice que espera que una persona apruebe, en la web, lo que se ejecutaría donde hay secretos. Sin él, no espera.
	Waiting *tasks.Hold `json:"waiting_approval,omitempty"`
	// Concurrency es el grupo de concurrencia: el declarado o el del entorno. ReplaceWaiting: la nueva sustituye a las que esperan.
	Concurrency    string `json:"concurrency,omitempty"`
	ReplaceWaiting bool   `json:"replace_waiting,omitempty"`
	// Needs son las tareas que tienen que haber salido bien en el mismo @N antes.
	Needs []string `json:"needs,omitempty"`
	// Warning: parece que despliega y no declara `environment` (es un aviso, no frena nada) y, a los miembros, que corre sola y
	// no se lanza porque el proyecto no tiene ninguna máquina.
	Warning string `json:"warning,omitempty"`
}

type taskListJSON struct {
	// Tx es el @N de la punta del que salen las definiciones.
	Tx uint64 `json:"tx"`
	// Supported en falso: el jig de la instalación todavía no sabe de tareas.
	Supported bool       `json:"supported"`
	Tasks     []taskJSON `json:"tasks"`
	// Retention es cuántos días se guardan las ejecuciones y sus archivos. Se cambia en la web, una persona que administra.
	Retention tasks.Retention `json:"retention"`
}

type taskRunIn struct {
	// Params son valores de los parámetros que declara la tarea; lo que falte toma su valor por omisión.
	Params map[string]string `json:"params,omitempty"`
}

func (a *API) registerTasks(b string) {
	a.handle("GET "+b+"/tasks", a.any(a.taskList))
	a.handle("POST "+b+"/tasks/{task}/run", a.need(a.taskRun))
	a.handle("POST "+b+"/task-runs/{id}/repeat", a.need(a.taskRunRepeat))
	a.handle("POST "+b+"/task-runs/{id}/cancel", a.need(a.taskRunCancel))
	a.handle("GET "+b+"/task-runs", a.need(a.taskRunList))
	a.handle("GET "+b+"/task-runs/{id}", a.need(a.taskRunGet))
	a.handle("DELETE "+b+"/task-runs/{id}", a.need(a.taskRunDelete))
	a.handle("GET "+b+"/task-runs/{id}/log", a.need(a.taskRunLog))
	a.handle("GET "+b+"/task-runs/{id}/files/{file}", a.need(a.taskRunFile))
}

// taskProject resuelve el proyecto de la ruta para quien es miembro. Con falso ya contestó.
func (a *API) taskProject(w http.ResponseWriter, r *http.Request, c caller) (store.Organization, store.Project, bool) {
	org, p, _, good := a.projectFor(w, r, c)
	if !good {
		return org, p, false
	}
	if !a.d.Authz.Member(r.Context(), c.actor, authz.ProjectRes(p)) {
		fail(w, http.StatusNotFound, "not_found", "Las ejecuciones de las tareas son de los miembros del proyecto.")
		return org, p, false
	}
	if a.t.TaskRuns == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "Las tareas en runners no están disponibles en este servidor.")
		return org, p, false
	}
	w.Header().Set("Cache-Control", "private, no-store")
	return org, p, true
}

// failTask traduce lo que contesta internal/tasks.
func (a *API) failTask(w http.ResponseWriter, r *http.Request, err error) {
	switch accounts.KindOf(err) {
	case accounts.KindNotFound:
		fail(w, http.StatusNotFound, "not_found", err.Error())
	case accounts.KindForbidden:
		fail(w, http.StatusForbidden, "forbidden", err.Error())
	case accounts.KindInvalid:
		failField(w, http.StatusUnprocessableEntity, "invalid", err.Error(), err)
	case accounts.KindQuota:
		fail(w, http.StatusPaymentRequired, "quota_exceeded", err.Error())
	default:
		slog.ErrorContext(r.Context(), "api: tareas", "ruta", r.Pattern, "error", err)
		a.failJD(w, err)
	}
}

// taskRunOf lee la ejecución de la ruta. Con falso ya contestó.
func (a *API) taskRunOf(w http.ResponseWriter, r *http.Request, p store.Project) (store.TaskRun, bool) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		fail(w, http.StatusNotFound, "not_found", "Esa ejecución no existe.")
		return store.TaskRun{}, false
	}
	run, err := a.t.TaskRuns.Get(r.Context(), p, id)
	if err != nil {
		a.failTask(w, r, err)
		return run, false
	}
	return run, true
}

func stampOf(t pgtype.Timestamptz) *time.Time {
	if !t.Valid {
		return nil
	}
	return &t.Time
}

func (a *API) taskRunView(org store.Organization, p store.Project, run store.TaskRun) taskRunJSON {
	return taskRunJSON{ID: run.ID.String(), Task: run.Task, Tx: uint64(run.Tx), State: run.State, Trigger: run.TriggerKind,
		By: run.ActorName, Runner: run.RunnerName, Params: tasks.Values(run), UsesSecrets: len(run.SecretNames) > 0, Environment: run.Environment,
		Concurrency: run.ConcurrencyGroup, Needs: run.Needs, Canceling: run.CancelAt.Valid && tasks.Active(run.State), ExitCode: run.ExitCode, TimedOut: run.TimedOut,
		DurationMs: run.DurationMs, Detail: run.Detail, CreatedAt: run.CreatedAt.Time, StartedAt: stampOf(run.StartedAt),
		FinishedAt: stampOf(run.FinishedAt), URL: a.webURL("/" + org.Slug + "/" + p.Slug + "/tareas/ejecuciones/" + run.ID.String())}
}

func (a *API) taskRunList(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, good := a.taskProject(w, r, c)
	if !good {
		return
	}
	q := r.URL.Query()
	tx, err := tasks.ParseTx(q.Get("tx"))
	if err != nil {
		a.failTask(w, r, err)
		return
	}
	runs, err := a.t.TaskRuns.List(r.Context(), p, tasks.Filter{Task: q.Get("task"), State: q.Get("state"), By: q.Get("by"), Tx: tx, Trigger: q.Get("trigger")})
	if err != nil {
		a.failTask(w, r, err)
		return
	}
	items := make([]taskRunJSON, len(runs))
	for i, run := range runs {
		items[i] = a.taskRunView(org, p, run)
	}
	if page, good := paginate(w, r, items, func(x taskRunJSON) string { return x.ID }, seqKey); good {
		ok(w, page)
	}
}

func (a *API) taskRunGet(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, good := a.taskProject(w, r, c)
	if !good {
		return
	}
	run, good := a.taskRunOf(w, r, p)
	if !good {
		return
	}
	ctx := r.Context()
	runs := a.t.TaskRuns
	// Que jig no conteste no tapa lo anotado.
	if fresh, err := runs.Refresh(ctx, p, run, 3*time.Second); err != nil {
		slog.WarnContext(ctx, "api: no se pudo poner al día la ejecución", "ejecución", run.ID, "error", err)
	} else {
		run = fresh
	}
	out := taskRunDetailJSON{Run: a.taskRunView(org, p, run), Waiting: taskWait(ctx, runs, p, run), Files: []taskRunFileJSON{}}
	var err error
	if out.Diagnosis, err = a.taskDiagnosis(ctx, org, p, run); err != nil {
		a.failTask(w, r, err)
		return
	}
	if out.Log, out.LogCut, err = runs.LogTail(ctx, run, taskLogInJSON); err != nil {
		a.failTask(w, r, err)
		return
	}
	if out.Log == "" { // sin envíos en vivo queda la salida final
		out.Log = run.Output
	}
	files, err := runs.Files(ctx, run)
	if err != nil {
		a.failTask(w, r, err)
		return
	}
	for _, f := range files {
		out.Files = append(out.Files, taskRunFileJSON{ID: f.ID.String(), Path: f.Path, Size: f.Size, SHA256: f.Sha256})
	}
	okDiff(w, out)
}

// taskDiagnosis es por qué pudo fallar run; nil si no hay nada que decir.
func (a *API) taskDiagnosis(ctx context.Context, org store.Organization, p store.Project, run store.TaskRun) (*taskDiagnosisJSON, error) {
	d, err := a.t.TaskRuns.Diagnose(ctx, p, run)
	if err != nil || len(d.Summary) == 0 {
		return nil, err
	}
	out := &taskDiagnosisJSON{MachineFailures: d.MachineFailures, Summary: d.Summary}
	if ok := d.LastOK; ok != nil {
		out.LastOKRun, out.LastOKTx, out.LastOKAt = ok.ID.String(), ok.Tx, &ok.At
	}
	if d.Changed(run) {
		out.CompareURL = a.webURL("/" + org.Slug + "/" + p.Slug + "/comparar/@" + strconv.FormatUint(d.LastOK.Tx, 10) + "..@" + strconv.FormatInt(run.Tx, 10))
	}
	return out, nil
}

func (a *API) taskRunLog(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, good := a.taskProject(w, r, c)
	if !good {
		return
	}
	run, good := a.taskRunOf(w, r, p)
	if !good {
		return
	}
	var log bytes.Buffer
	if run.LogBytes == 0 {
		log.WriteString(run.Output)
	} else if err := a.t.TaskRuns.WriteLog(r.Context(), run, &log); err != nil {
		a.failTask(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(log.Bytes())
}

func (a *API) taskRunFile(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, good := a.taskProject(w, r, c)
	if !good {
		return
	}
	run, good := a.taskRunOf(w, r, p)
	if !good {
		return
	}
	id, err := uuid.Parse(r.PathValue("file"))
	if err != nil {
		fail(w, http.StatusNotFound, "not_found", "Esa ejecución no tiene ese archivo.")
		return
	}
	f, row, err := a.t.TaskRuns.OpenFile(r.Context(), p, run, id)
	if err != nil {
		if accounts.KindOf(err) != accounts.KindNotFound {
			slog.ErrorContext(r.Context(), "api: no se pudo abrir un archivo de tarea", "ejecución", run.ID, "error", err)
		}
		fail(w, http.StatusNotFound, "not_found", "Esa ejecución no tiene ese archivo.")
		return
	}
	defer f.Close()
	// Es contenido ajeno: siempre como descarga y sin tipo que un navegador interprete. Sale según se lee.
	out := w.(*bufWriter).direct()
	h := out.Header()
	h.Set("Content-Type", "application/octet-stream")
	h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": path.Base(strings.TrimSpace(row.Path))}))
	http.ServeContent(out, r, "", row.CreatedAt.Time, f)
}

// taskList son las tareas de la punta, para quien puede leer el proyecto, como la pestaña «Tareas».
func (a *API) taskList(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	runs := a.t.TaskRuns
	if runs == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "Las tareas en runners no están disponibles en este servidor.")
		return
	}
	if p.JigdUnlinkedName != nil {
		fail(w, http.StatusConflict, "conflict", "Este proyecto no está enlazado con jig: no hay de dónde leer las tareas.")
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	ctx := r.Context()
	retention, err := runs.Secrets.Retention(ctx, p.ID)
	if err != nil {
		a.failTask(w, r, err)
		return
	}
	defs, err := tasks.Load(ctx, runs.Jig, p.JigdProject, 0)
	if errors.Is(err, tasks.ErrNoSupport) {
		ok(w, taskListJSON{Tasks: []taskJSON{}, Retention: retention})
		return
	}
	if err != nil {
		a.failTask(w, r, err)
		return
	}
	mayLand := !c.actor.IsAnonymous() && !p.ArchivedAt.Valid && a.can(ctx, c, authz.ProjectLand, p) && a.gateOpen(ctx, c, p)
	out := taskListJSON{Tx: defs.Tx, Supported: true, Tasks: []taskJSON{}, Retention: retention}
	noMachine := ""
	if a.d.Authz.Member(ctx, c.actor, authz.ProjectRes(p)) {
		if noMachine, err = runs.NoMachines(ctx, p, defs.Tasks); err != nil {
			a.failTask(w, r, err)
			return
		}
	}
	for _, d := range defs.Tasks {
		accepted, err := runs.Secrets.Approved(ctx, p.ID, d.Name, d.Fingerprint())
		if err != nil {
			a.failTask(w, r, err)
			return
		}
		var hold tasks.Hold
		if d.Problem == "" {
			if hold, err = runs.Clearance(ctx, p, d, defs.Tx); err != nil {
				a.failTask(w, r, err)
				return
			}
		}
		x := taskJSON{Name: d.Name, Run: d.Run, RunsOn: d.RunsOn, TimeoutS: d.TimeoutS, Files: d.Files, Secrets: d.Secrets, On: d.On,
			At: d.At, Days: d.Days, Environment: d.Environment, Params: []taskParamJSON{}, Problem: d.Problem, Accepted: accepted,
			Warning: d.DeployWarning(), Concurrency: d.Group(), ReplaceWaiting: d.ReplaceWaiting, Needs: d.Needs,
			CanRun: mayLand && accepted && d.Problem == "" && !d.HasSecrets() && !hold.Waiting()}
		// Va en warning, que jh y MCP ya enseñan, también los anteriores.
		if d.Problem == "" && d.Automatic() && noMachine != "" {
			x.Warning = strings.TrimSpace(x.Warning + " " + noMachine)
		}
		// Los nombres de lo que cambió son del árbol: para miembros, como las ejecuciones.
		if hold.Waiting() && a.d.Authz.Member(ctx, c.actor, authz.ProjectRes(p)) {
			x.Waiting = &hold
		}
		for _, pr := range d.Params {
			x.Params = append(x.Params, taskParamJSON{Name: pr.Name, Default: pr.Default, Options: pr.Options})
		}
		out.Tasks = append(out.Tasks, x)
	}
	okDiff(w, out)
}

// taskLauncher comprueba que quien pide puede lanzar ahora: miembro, con permiso de entrar cambios y sin freno. Con falso ya
// contestó.
func (a *API) taskLauncher(w http.ResponseWriter, r *http.Request, c caller) (store.Organization, store.Project, store.User, bool) {
	var u store.User
	org, p, good := a.taskProject(w, r, c)
	if !good {
		return org, p, u, false
	}
	if !a.can(r.Context(), c, authz.ProjectLand, p) {
		a.deny(w, r, c, authz.ProjectLand, "project", p.Slug)
		return org, p, u, false
	}
	// Un agente parado o fuera de su horario no entra cambios: tampoco manda correr nada.
	if !a.gateBlocked(w, r, c, p) || c.actor.Kind == "agent" && !a.canEnter(w, r, c, p) {
		return org, p, u, false
	}
	u, err := a.d.Q.GetUser(r.Context(), c.actor.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la cuenta.")
		return org, p, u, false
	}
	return org, p, u, true
}

// gateOpen dice si ningún freno para ahora a quien pide: lo que taskLauncher exige además del permiso, sin contestar ni
// anotar nada.
func (a *API) gateOpen(ctx context.Context, c caller, p store.Project) bool {
	if c.actor.Kind == "agent" && a.gate != nil && a.gate.PuedeEntrar(ctx, c.actor, p) != nil {
		return false
	}
	if a.com.Com == nil {
		return true
	}
	u, err := a.d.Q.GetUser(ctx, c.actor.ID)
	if err != nil {
		return false
	}
	if blocked, err := a.com.Com.BlockedInProject(ctx, p.ID, u); err == nil && blocked {
		return false
	}
	return a.com.Com.CheckOrgBlock(ctx, p, u) == nil
}

// taskRunStarted contesta con la ejecución recién pedida, como haya quedado tras enviarla.
func (a *API) taskRunStarted(w http.ResponseWriter, r *http.Request, org store.Organization, p store.Project, run store.TaskRun) {
	if fresh, err := a.t.TaskRuns.Get(r.Context(), p, run.ID); err == nil {
		run = fresh
	}
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(a.taskRunView(org, p, run))
}

func (a *API) taskRun(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, u, good := a.taskLauncher(w, r, c)
	if !good {
		return
	}
	var in taskRunIn
	if !decodeBody(w, r, &in) {
		return
	}
	// Sin Tx: siempre la punta. Quien llama no elige de qué @N sale la orden.
	run, err := a.t.TaskRuns.Run(r.Context(), tasks.Request{Project: p, Actor: c.actor, Name: u.Handle, IP: c.ip,
		Task: r.PathValue("task"), Params: in.Params})
	if err != nil {
		a.failTask(w, r, err)
		return
	}
	a.taskRunStarted(w, r, org, p, run)
}

func (a *API) taskRunRepeat(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, u, good := a.taskLauncher(w, r, c)
	if !good {
		return
	}
	old, good := a.taskRunOf(w, r, p)
	if !good {
		return
	}
	run, err := a.t.TaskRuns.Repeat(r.Context(), p, c.actor, u.Handle, c.ip, old.ID, 0)
	if err != nil {
		a.failTask(w, r, err)
		return
	}
	a.taskRunStarted(w, r, org, p, run)
}

// taskRunDelete borra una ejecución terminada, con su registro y sus archivos: no vuelve, así que es de una persona.
func (a *API) taskRunDelete(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, good := a.taskProject(w, r, c)
	if !good {
		return
	}
	if !c.actor.IsHuman() {
		fail(w, http.StatusForbidden, "people_only", "Borrar una ejecución es de personas: no vuelve. Pídeselo a quien responde por ti (en MCP, ask_question).")
		return
	}
	if !a.can(r.Context(), c, authz.ProjectSettings, p) {
		a.deny(w, r, c, authz.ProjectSettings, "project", p.Slug)
		return
	}
	run, good := a.taskRunOf(w, r, p)
	if !good {
		return
	}
	// La web pregunta antes de borrar; aquí se confirma con confirm=true.
	if r.URL.Query().Get("confirm") != "true" {
		fail(w, http.StatusConflict, "confirmation_required", "No se ha borrado nada: se perderían su registro y sus archivos, y no se puede deshacer. Si es lo que quieres, repite con confirm=true (en jh, --confirmar).")
		return
	}
	if err := a.t.TaskRuns.Delete(r.Context(), p, c.actor, c.ip, run.ID); err != nil {
		a.failTask(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) taskRunCancel(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, good := a.taskProject(w, r, c)
	if !good {
		return
	}
	run, good := a.taskRunOf(w, r, p)
	if !good {
		return
	}
	if err := a.t.TaskRuns.Cancel(r.Context(), p, c.actor, c.ip, run.ID); err != nil {
		a.failTask(w, r, err)
		return
	}
	if fresh, err := a.t.TaskRuns.Get(r.Context(), p, run.ID); err == nil {
		run = fresh
	}
	ok(w, a.taskRunView(org, p, run))
}
