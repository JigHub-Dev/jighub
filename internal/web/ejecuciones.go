package web

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/ansi"
	"jighub/internal/authz"
	"jighub/internal/ocultos"
	"jighub/internal/purgados"
	"jighub/internal/store"
	"jighub/internal/tasks"
	"jighub/internal/tokens"
)

// Ejecuciones de las tareas en runners (docs/diseno/TAREAS-EN-RUNNERS.md): pedirlas, verlas, cancelarlas y repetirlas, y el
// buzón por el que la máquina que tiene el trabajo pide los secretos y entrega registro y archivos. Lo que la máquina entrega es
// contenido ajeno: el registro se enseña como texto y los archivos solo se descargan.

const (
	// taskLogOnPage es cuánto del final del registro enseña la página; entero se descarga.
	taskLogOnPage = 128 << 10
	// taskUploadTime es lo que puede tardar en llegar un archivo.
	taskUploadTime = 10 * time.Minute
	// taskLogBody cabe un trozo de 64 KiB en base64 dentro de su JSON.
	taskLogBody = 128 << 10
)

// wireTaskRuns crea el servicio de ejecuciones. Sin jigd no hay ejecuciones.
func (s *Server) wireTaskRuns() {
	if s.jd == nil {
		return
	}
	runs := tasks.NewRuns(tasks.RunsConfig{Pool: s.pool, Authz: s.authz, Jig: s.jd, Secrets: s.taskSecrets, Runners: s.runners,
		Space: s.space, Quota: s.quota, BaseURL: s.cfg.BaseURL, DataDir: s.cfg.DataDir})
	runs.Purged = purgados.In(s.cfg.DataDir) // una ejecución borrada no vuelve al restaurar (purgados.go)
	s.wireTaskNotices(runs)
	s.taskRuns, s.taskState = runs, runs
}

// TaskRuns es el servicio de ejecuciones, para la cola; nil sin jigd.
func (s *Server) TaskRuns() *tasks.Runs {
	runs, _ := s.taskState.(*tasks.Runs)
	return runs
}

func (s *Server) routesTaskRuns(g, p *http.ServeMux) {
	if s.TaskRuns() == nil {
		return
	}
	const base = "/{org}/{proj}/tareas/ejecuciones"
	p.HandleFunc("POST /{org}/{proj}/tareas/ejecutar", s.project(s.taskRunCreate))
	p.HandleFunc("GET "+base, s.project(s.taskRunList))
	p.HandleFunc("GET "+base+"/{id}", s.project(s.taskRunPage))
	p.HandleFunc("GET "+base+"/{id}/vivo", s.project(s.taskRunLive))
	p.HandleFunc("GET "+base+"/{id}/registro", s.project(s.taskRunLog))
	p.HandleFunc("GET "+base+"/{id}/archivos/{file}", s.project(s.taskRunFile))
	p.HandleFunc("GET "+base+"/{id}/archivos.zip", s.project(s.taskRunZip))
	p.HandleFunc("GET "+base+"/{id}/archivos/{file}/ver", s.project(s.taskRunPeek))
	p.HandleFunc("GET "+base+"/{id}/archivos/{file}/imagen", s.project(s.taskRunPeek))
	p.HandleFunc("POST "+base+"/{id}/cancelar", s.project(s.taskRunCancel))
	p.HandleFunc("POST "+base+"/{id}/repetir", s.project(s.taskRunRepeat))
	p.HandleFunc("POST "+base+"/{id}/borrar", s.project(s.taskRunDelete))

	g.HandleFunc("GET "+tasks.OutboxPrefix+"{run}/secrets", s.taskOutboxSecrets)
	g.HandleFunc("POST "+tasks.OutboxPrefix+"{run}/log", s.taskOutboxLog)
	g.HandleFunc("PUT "+tasks.OutboxPrefix+"{run}/files/{path...}", s.taskOutboxFile)
}

// ---------- pantallas ----------

// TaskRunRow es una ejecución en la lista.
type TaskRunRow struct {
	Run     store.TaskRun
	State   string
	Trigger string
	URL     string
}

// TaskRunsVM es la lista de ejecuciones.
type TaskRunsVM struct {
	Page
	Ref    ProjectRef
	Filter tasks.Filter
	Change string // lo escrito en el filtro de @N
	States []string
	Error  string // un filtro que no vale
	Days   int    // cuánto se guardan
	Rows   []TaskRunRow
}

// Filtered dice si la lista está acotada.
func (v TaskRunsVM) Filtered() bool { return v.Filter != (tasks.Filter{}) || v.Change != "" }

// TaskParam es un parámetro con el que se lanzó.
type TaskParam struct{ Name, Value string }

// TaskRunVM es la página de una ejecución.
type TaskRunVM struct {
	Page
	Ref       ProjectRef
	Run       store.TaskRun
	State     string
	Trigger   string
	Who       string
	Params    []TaskParam
	Log       string
	LogCut    bool
	Files     []store.TaskRunFile
	Live      bool // todavía puede cambiar: la página se refresca sola
	Waiting   string
	Ahead     string // la ejecución que va delante en su grupo de concurrencia; vacío: ninguna
	CanCancel bool
	CanRepeat bool
	Retires   uint64 // repetirla pondría algo anterior a este @N, el puesto en su entorno; 0: no
	CanDelete bool
	FileDays  int // cuánto se guardan sus archivos
	// Diagnosis es por qué pudo fallar, en frases; LastOK, la ejecución buena anterior; Compare, lo que cambió desde ella.
	Diagnosis []string
	LastOK    string
	Compare   string
}

func (v TaskRunVM) URL() string {
	return v.Ref.Base() + "/tareas/ejecuciones/" + v.Run.ID.String()
}

// Duration es lo que tardó, o vacío.
func (v TaskRunVM) Duration() string {
	if v.Run.DurationMs == nil {
		return ""
	}
	return (time.Duration(*v.Run.DurationMs) * time.Millisecond).Round(time.Second).String()
}

func (v TaskRunVM) StateText() string {
	s := v.State
	if v.Run.CancelAt.Valid && tasks.Active(v.Run.State) {
		s += ", cancelando"
	}
	if v.Run.ExitCode != nil && *v.Run.ExitCode != 0 {
		s += " (salió con " + strconv.Itoa(int(*v.Run.ExitCode)) + ")"
	}
	return s
}

func taskTriggerLabel(t string) string {
	switch t {
	case tasks.TriggerManual:
		return "a mano"
	case tasks.TriggerRepeat:
		return "repetida a mano"
	case tasks.TriggerLand:
		return "al entrar un cambio"
	case tasks.TriggerGreen:
		return "al avanzar el verde"
	case tasks.TriggerRelease:
		return "al publicar una versión"
	case tasks.TriggerSchedule:
		return "por horario"
	case tasks.TriggerAuto:
		return "sola, por lo que sea"
	}
	return t
}

// taskMember deja pasar a los miembros del proyecto; para los demás, también en un proyecto público, la página no existe.
func (s *Server) taskMember(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) (authz.Actor, bool) {
	if u == nil || !s.authz.Member(r.Context(), actorOf(u), authz.ProjectRes(ref.Project)) {
		s.notFound(w, r)
		return authz.Actor{}, false
	}
	w.Header().Set("Cache-Control", "private, no-store")
	return actorOf(u), true
}

// taskRunOf lee la ejecución de la dirección. Si no está, ya respondió.
func (s *Server) taskRunOf(w http.ResponseWriter, r *http.Request, ref ProjectRef) (store.TaskRun, bool) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return store.TaskRun{}, false
	}
	run, err := s.TaskRuns().Get(r.Context(), ref.Project, id)
	if err != nil {
		if isUserFacing(err) {
			s.notFound(w, r)
		} else {
			slog.ErrorContext(r.Context(), "tareas: no se pudo leer la ejecución", "ejecución", id, "error", err)
			s.fail(w, r, http.StatusInternalServerError, "No pudimos abrir la ejecución", "Es un fallo nuestro; inténtalo de nuevo.")
		}
		return run, false
	}
	return run, true
}

func (s *Server) taskRunCreate(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	if u == nil {
		s.toLogin(w, r)
		return
	}
	actor, ok := s.taskMember(w, r, ref, u)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	params := map[string]string{}
	for k, v := range r.PostForm {
		if name, ok := strings.CutPrefix(k, "param."); ok && len(v) > 0 {
			params[name] = v[0]
		}
	}
	tx, err := strconv.ParseUint(formVal(r, "tx"), 10, 63)
	if err != nil || tx == 0 {
		s.finish(w, r, ref.Base()+"/tareas", errString("Recarga la página y vuelve a ejecutar la tarea."), "")
		return
	}
	run, err := s.TaskRuns().Run(r.Context(), tasks.Request{Project: ref.Project, Actor: actor, Name: u.Handle, IP: clientIP(r),
		Task: formVal(r, "task"), Tx: tx, Params: params})
	if err != nil {
		s.finish(w, r, ref.Base()+"/tareas", err, "")
		return
	}
	s.finish(w, r, ref.Base()+"/tareas/ejecuciones/"+run.ID.String(), nil, "")
}

func (s *Server) taskRunList(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	if _, ok := s.taskMember(w, r, ref, u); !ok {
		return
	}
	ctx := r.Context()
	q := r.URL.Query()
	vm := TaskRunsVM{Ref: ref, States: tasks.States, Change: strings.TrimSpace(q.Get("cambio")), Filter: tasks.Filter{
		Task: strings.TrimSpace(q.Get("tarea")), State: q.Get("estado"), By: strings.TrimSpace(q.Get("quien")), Trigger: q.Get("salio")}}
	var runs []store.TaskRun
	var err error
	if vm.Filter.Tx, err = tasks.ParseTx(vm.Change); err == nil {
		runs, err = s.TaskRuns().List(ctx, ref.Project, vm.Filter)
	}
	if err != nil && isUserFacing(err) {
		vm.Error, err = err.Error(), nil
	}
	var pg Page
	if err == nil {
		var keep tasks.Retention
		keep, err = s.taskSecrets.Retention(ctx, ref.Project.ID)
		vm.Days = keep.RunDays
	}
	if err == nil {
		pg, err = s.dbPage(ctx, ref, u, "tareas", "Ejecuciones", Crumb{Label: "Tareas", Href: ref.Base() + "/tareas"}, Crumb{Label: "Ejecuciones"})
	}
	if err != nil {
		slog.ErrorContext(ctx, "tareas: no se pudo listar", "proyecto", ref.Project.Slug, "error", err)
		s.fail(w, r, http.StatusInternalServerError, "No pudimos abrir las ejecuciones", "Es un fallo nuestro; inténtalo de nuevo.")
		return
	}
	vm.Page = pg
	for _, run := range runs {
		vm.Rows = append(vm.Rows, TaskRunRow{Run: run, State: tasks.StateLabel(run.State), Trigger: taskTriggerLabel(run.TriggerKind),
			URL: ref.Base() + "/tareas/ejecuciones/" + run.ID.String()})
	}
	s.render(w, r, http.StatusOK, taskRunsList(vm))
}

// taskRunView arma lo que se enseña de una ejecución, preguntando antes a jig cómo va.
func (s *Server) taskRunView(ctx context.Context, ref ProjectRef, actor authz.Actor, run store.TaskRun) (TaskRunVM, error) {
	runs := s.TaskRuns()
	// Que jig no conteste no tapa lo anotado.
	if fresh, err := runs.Refresh(ctx, ref.Project, run, 3*time.Second); err != nil {
		slog.WarnContext(ctx, "tareas: no se pudo poner al día la ejecución", "ejecución", run.ID, "error", err)
	} else {
		run = fresh
	}
	vm := TaskRunVM{Ref: ref, Run: run, State: tasks.StateLabel(run.State), Trigger: taskTriggerLabel(run.TriggerKind),
		Who: run.ActorName, Live: tasks.Active(run.State)}
	for name, value := range tasks.Values(run) {
		vm.Params = append(vm.Params, TaskParam{name, value})
	}
	slices.SortFunc(vm.Params, func(a, b TaskParam) int { return strings.Compare(a.Name, b.Name) })
	// Por qué no arranca: lo mismo que contestan la API, MCP y `jh` (tasks/espera.go).
	wait, err := runs.Why(ctx, ref.Project, run)
	if err != nil {
		return vm, err
	}
	vm.Waiting = wait.Reason
	if wait.Ahead != uuid.Nil {
		vm.Ahead = ref.Base() + "/tareas/ejecuciones/" + wait.Ahead.String()
	}
	keep, err := s.taskSecrets.Retention(ctx, ref.Project.ID)
	if err != nil {
		return vm, err
	}
	vm.FileDays = keep.FileDays
	if vm.Log, vm.LogCut, err = runs.LogTail(ctx, run, taskLogOnPage); err != nil {
		return vm, err
	}
	if vm.Log == "" { // sin envíos en vivo queda la salida final
		vm.Log = run.Output
	}
	if vm.Files, err = runs.Files(ctx, run); err != nil {
		return vm, err
	}
	diag, err := runs.Diagnose(ctx, ref.Project, run)
	if err != nil {
		return vm, err
	}
	vm.Diagnosis = diag.Summary
	if diag.LastOK != nil {
		vm.LastOK = ref.Base() + "/tareas/ejecuciones/" + diag.LastOK.ID.String()
	}
	if diag.Changed(run) {
		vm.Compare = ref.Base() + "/comparar/@" + strconv.FormatUint(diag.LastOK.Tx, 10) + "..@" + strconv.FormatInt(run.Tx, 10)
	}
	vm.CanCancel = vm.Live && !run.CancelAt.Valid && runs.MayCancel(ctx, ref.Project, actor, run)
	vm.CanDelete = !vm.Live && s.taskSecrets.CanAdmin(ctx, actor, ref.Project)
	if !vm.Live && !ref.Project.ArchivedAt.Valid {
		if len(run.SecretNames) > 0 {
			vm.CanRepeat = s.taskSecrets.CanAdmin(ctx, actor, ref.Project)
		} else {
			vm.CanRepeat = actor.IsHuman() && s.authz.Can(ctx, actor, authz.ProjectLand, authz.ProjectRes(ref.Project))
		}
	}
	if vm.CanRepeat && run.Environment != "" {
		floor, err := s.q.EnvironmentFloor(ctx, store.EnvironmentFloorParams{ProjectID: ref.Project.ID, Environment: run.Environment})
		if err != nil {
			return vm, err
		}
		if floor > run.Tx {
			vm.Retires = uint64(floor)
		}
	}
	return vm, nil
}

func (s *Server) taskRunPage(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	actor, ok := s.taskMember(w, r, ref, u)
	if !ok {
		return
	}
	run, ok := s.taskRunOf(w, r, ref)
	if !ok {
		return
	}
	ctx := r.Context()
	vm, err := s.taskRunView(ctx, ref, actor, run)
	if err == nil {
		vm.Page, err = s.dbPage(ctx, ref, u, "tareas", "Ejecución de "+run.Task,
			Crumb{Label: "Tareas", Href: ref.Base() + "/tareas"}, Crumb{Label: run.Task})
	}
	if err != nil {
		slog.ErrorContext(ctx, "tareas: no se pudo abrir la ejecución", "ejecución", run.ID, "error", err)
		s.fail(w, r, http.StatusInternalServerError, "No pudimos abrir la ejecución", "Es un fallo nuestro; inténtalo de nuevo.")
		return
	}
	if kind, msg := s.avisoTake(w, r); msg != "" {
		vm.FlashKind, vm.Flash = kind, msg
	}
	s.render(w, r, http.StatusOK, taskRunShow(vm))
}

// taskRunLive es el trozo que la página vuelve a pedir mientras la ejecución puede cambiar.
func (s *Server) taskRunLive(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	actor, ok := s.taskMember(w, r, ref, u)
	if !ok {
		return
	}
	run, ok := s.taskRunOf(w, r, ref)
	if !ok {
		return
	}
	vm, err := s.taskRunView(r.Context(), ref, actor, run)
	if err != nil {
		slog.WarnContext(r.Context(), "tareas: no se pudo refrescar", "ejecución", run.ID, "error", err)
		w.WriteHeader(http.StatusNoContent) // htmx deja lo que había y vuelve a probar
		return
	}
	status := http.StatusOK
	if !vm.Live {
		status = 286 // htmx pinta la respuesta y deja de preguntar
	}
	s.render(w, r, status, taskRunBody(vm))
}

// logHTML es el registro como se enseña: con sus colores de terminal y los caracteres que no se ven marcados. La descarga lleva
// los bytes tal cual.
func logHTML(log string) string { return ocultos.MarkHTML(ansi.HTML(log)) }

func (s *Server) taskRunLog(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	if _, ok := s.taskMember(w, r, ref, u); !ok {
		return
	}
	run, ok := s.taskRunOf(w, r, ref)
	if !ok {
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": "registro-" + run.ID.String() + ".txt"}))
	if run.LogBytes == 0 {
		_, _ = io.WriteString(w, run.Output)
		return
	}
	if err := s.TaskRuns().WriteLog(r.Context(), run, w); err != nil {
		slog.WarnContext(r.Context(), "tareas: el registro se cortó al descargarlo", "ejecución", run.ID, "error", err)
		panic(http.ErrAbortHandler) // que no parezca entero
	}
}

func (s *Server) taskRunFile(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	if _, ok := s.taskMember(w, r, ref, u); !ok {
		return
	}
	run, ok := s.taskRunOf(w, r, ref)
	if !ok {
		return
	}
	id, err := uuid.Parse(r.PathValue("file"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	f, row, err := s.TaskRuns().OpenFile(r.Context(), ref.Project, run, id)
	if err != nil {
		if !isUserFacing(err) {
			slog.ErrorContext(r.Context(), "tareas: no se pudo abrir un archivo", "ejecución", run.ID, "error", err)
		}
		s.notFound(w, r)
		return
	}
	defer f.Close()
	// Siempre como descarga y sin tipo que el navegador interprete.
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": path.Base(row.Path)}))
	http.ServeContent(w, r, "", row.CreatedAt.Time, f)
}

func (s *Server) taskRunCancel(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	if u == nil {
		s.toLogin(w, r)
		return
	}
	actor, ok := s.taskMember(w, r, ref, u)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	run, ok := s.taskRunOf(w, r, ref)
	if !ok {
		return
	}
	err := s.TaskRuns().Cancel(r.Context(), ref.Project, actor, clientIP(r), run.ID)
	s.finish(w, r, ref.Base()+"/tareas/ejecuciones/"+run.ID.String(), err, "Cancelación pedida.")
}

func (s *Server) taskRunRepeat(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	if u == nil {
		s.toLogin(w, r)
		return
	}
	actor, ok := s.taskMember(w, r, ref, u)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	run, ok := s.taskRunOf(w, r, ref)
	if !ok {
		return
	}
	retires, _ := strconv.ParseUint(r.PostFormValue("retira"), 10, 64)
	again, err := s.TaskRuns().Repeat(r.Context(), ref.Project, actor, u.Handle, clientIP(r), run.ID, retires)
	if err != nil {
		s.finish(w, r, ref.Base()+"/tareas/ejecuciones/"+run.ID.String(), err, "")
		return
	}
	s.finish(w, r, ref.Base()+"/tareas/ejecuciones/"+again.ID.String(), nil, "")
}

// taskRunDelete borra una ejecución terminada, con su registro y sus archivos.
func (s *Server) taskRunDelete(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	if u == nil {
		s.toLogin(w, r)
		return
	}
	actor, ok := s.taskMember(w, r, ref, u)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	run, ok := s.taskRunOf(w, r, ref)
	if !ok {
		return
	}
	if err := s.TaskRuns().Delete(r.Context(), ref.Project, actor, clientIP(r), run.ID); err != nil {
		s.finish(w, r, ref.Base()+"/tareas/ejecuciones/"+run.ID.String(), err, "")
		return
	}
	s.finish(w, r, ref.Base()+"/tareas/ejecuciones", nil, "Ejecución borrada, con su registro y sus archivos.")
}

// ---------- el buzón de la máquina ----------

func (s *Server) taskOutboxError(w http.ResponseWriter, status int, msg string) {
	s.writeJSON(w, status, map[string]string{"error": msg})
}

// taskBox comprueba el token del trabajo y la prueba DPoP, y que la clave sea la de la máquina que tiene ese trabajo. Si no, ya
// respondió. done: la ejecución terminó y todo lo demás cuadraba con el token.
func (s *Server) taskBox(w http.ResponseWriter, r *http.Request, askJig bool) (ctx context.Context, box tasks.Box, done, ok bool) {
	ctx = r.Context()
	w.Header().Set("Cache-Control", "no-store")
	runs := s.TaskRuns()
	id, err := uuid.Parse(r.PathValue("run"))
	scheme, token, _ := strings.Cut(r.Header.Get("Authorization"), " ")
	proofs := r.Header.Values("DPoP")
	// Primero el token: no cuesta nada y sin él no se gasta una prueba ni se lee la base.
	if err != nil || !strings.EqualFold(scheme, "Bearer") || !runs.CheckToken(id, token) || len(proofs) != 1 {
		s.taskOutboxError(w, http.StatusUnauthorized, "Falta el token del trabajo o la prueba de la máquina.")
		return ctx, box, false, false
	}
	htu := strings.TrimRight(s.cfg.BaseURL, "/") + r.URL.EscapedPath()
	jkt, err := s.exch.Proof(ctx, proofs[0], r.Method, htu, token)
	if errors.Is(err, tokens.ErrDPoP) {
		s.taskOutboxError(w, http.StatusUnauthorized, "La prueba DPoP no vale.")
		return ctx, box, false, false
	}
	if err == nil {
		ctx, box, err = runs.Open(ctx, id, jkt, askJig)
	}
	switch {
	case errors.Is(err, tasks.ErrNotYours):
		s.taskOutboxError(w, http.StatusForbidden, "Este trabajo no es de esta máquina.")
	case errors.Is(err, tasks.ErrOver):
		return ctx, box, true, false
	case err != nil:
		slog.ErrorContext(r.Context(), "tareas: buzón", "ejecución", id, "error", err)
		s.taskOutboxError(w, http.StatusServiceUnavailable, "No se pudo comprobar el trabajo; vuelve a intentarlo.")
	default:
		return ctx, box, false, true
	}
	return ctx, box, false, false
}

func (s *Server) taskOutboxSecrets(w http.ResponseWriter, r *http.Request) {
	// Los secretos preguntan siempre a jig quién tiene el trabajo.
	ctx, box, done, ok := s.taskBox(w, r, true)
	if done {
		s.taskOutboxError(w, http.StatusConflict, "La ejecución ya terminó.")
		return
	}
	if !ok {
		return
	}
	env, err := s.TaskRuns().TakeSecrets(ctx, box, clientIP(r))
	var missing *tasks.MissingSecretError
	switch {
	case err == nil:
		s.writeJSON(w, http.StatusOK, map[string]any{"env": env})
	case errors.Is(err, tasks.ErrTaken):
		s.taskOutboxError(w, http.StatusConflict, "Los secretos de esta ejecución ya se entregaron.")
	case errors.Is(err, tasks.ErrRevoked), errors.Is(err, tasks.ErrNotAccepted), errors.Is(err, tasks.ErrRunnerNotAllowed), errors.Is(err, tasks.ErrDefinitionChanged), errors.As(err, &missing):
		s.taskOutboxError(w, http.StatusForbidden, capitalize(err.Error())+".")
	default:
		slog.ErrorContext(ctx, "tareas: no se entregaron los secretos", "ejecución", box.Run.ID, "error", err)
		s.taskOutboxError(w, http.StatusServiceUnavailable, "No se pudieron entregar los secretos.")
	}
}

func (s *Server) taskOutboxLog(w http.ResponseWriter, r *http.Request) {
	ctx, box, done, ok := s.taskBox(w, r, false)
	if done {
		s.writeJSON(w, http.StatusOK, map[string]bool{"stop": true})
		return
	}
	if !ok {
		return
	}
	var in struct {
		Offset int64  `json:"offset"`
		Data   []byte `json:"data"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, taskLogBody)).Decode(&in); err != nil || len(in.Data) > tasks.MaxLogChunk {
		s.taskOutboxError(w, http.StatusBadRequest, "Se espera {offset, data} con hasta 64 KiB en base64.")
		return
	}
	stop, err := s.TaskRuns().AppendLog(ctx, box, in.Offset, in.Data)
	if err != nil {
		slog.ErrorContext(ctx, "tareas: no se guardó un trozo del registro", "ejecución", box.Run.ID, "error", err)
		s.taskOutboxError(w, http.StatusServiceUnavailable, "No se pudo guardar el registro.")
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]bool{"stop": stop})
}

func (s *Server) taskOutboxFile(w http.ResponseWriter, r *http.Request) {
	ctx, box, done, ok := s.taskBox(w, r, false)
	if done {
		s.taskOutboxError(w, http.StatusConflict, "La ejecución ya terminó.")
		return
	}
	if !ok {
		return
	}
	rc := http.NewResponseController(w)
	_ = rc.SetReadDeadline(time.Now().Add(taskUploadTime))
	_ = rc.SetWriteDeadline(time.Now().Add(taskUploadTime + time.Minute))
	err := s.TaskRuns().PutFile(ctx, box, r.PathValue("path"), http.MaxBytesReader(w, r.Body, tasks.MaxFileBytes+1), r.ContentLength)
	var tooBig *http.MaxBytesError
	switch {
	case err == nil:
		w.WriteHeader(http.StatusNoContent)
	case errors.Is(err, tasks.ErrFile):
		s.taskOutboxError(w, http.StatusUnprocessableEntity, capitalize(err.Error())+".")
	case errors.As(err, &tooBig):
		s.taskOutboxError(w, http.StatusRequestEntityTooLarge, "El archivo pasa de 25 MiB.")
	case errors.Is(err, tasks.ErrBusy):
		w.Header().Set("Retry-After", "10")
		s.taskOutboxError(w, http.StatusTooManyRequests, capitalize(err.Error())+".")
	default:
		slog.ErrorContext(ctx, "tareas: no se guardó un archivo", "ejecución", box.Run.ID, "error", err)
		s.taskOutboxError(w, http.StatusServiceUnavailable, "No se pudo guardar el archivo.")
	}
}
