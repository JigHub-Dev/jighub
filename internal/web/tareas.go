package web

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/tasks"
)

// Tareas en runners (docs/diseno/TAREAS-EN-RUNNERS.md): la pestaña «Tareas» y la de sus secretos. Las ejecuciones están en
// ejecuciones.go.

func init() {
	for k, v := range map[string]string{
		audit.TaskSecretSet:        "Guardó un secreto de tareas",
		audit.TaskSecretDeleted:    "Borró un secreto de tareas",
		audit.TaskAccepted:         "Aceptó la definición de una tarea",
		audit.TaskUnaccepted:       "Retiró la aceptación de una tarea",
		audit.TaskRunnerAllowed:    "Autorizó a una máquina a recibir secretos",
		audit.TaskRunnerDisallowed: "Quitó a una máquina los secretos",
		audit.TaskSecretsDelivered: "Entregó secretos a una máquina",
		audit.TaskRunRequested:     "Pidió ejecutar una tarea",
		audit.TaskRunCanceled:      "Canceló la ejecución de una tarea",
		audit.TaskRunDeleted:       "Borró una ejecución de una tarea",
		audit.TaskRetentionSet:     "Cambió cuánto se guardan las ejecuciones de tareas",
		audit.TaskRunsFreed:        "Liberó espacio borrando ejecuciones de tareas antiguas o sus archivos",
	} {
		auditLabels[k] = v
	}
}

func (s *Server) registerTareas(p *http.ServeMux) {
	p.HandleFunc("GET /{org}/{proj}/tareas", s.project(s.tareasPage))
	p.HandleFunc("GET /{org}/{proj}/tareas/secretos", s.project(s.tareasSecretos))
	p.HandleFunc("POST /{org}/{proj}/tareas/secretos", s.project(s.tareaSecretoGuardar))
	p.HandleFunc("POST /{org}/{proj}/tareas/secretos/borrar", s.project(s.tareaSecretoBorrar))
	p.HandleFunc("POST /{org}/{proj}/tareas/maquinas", s.project(s.tareaMaquina))
	p.HandleFunc("POST /{org}/{proj}/tareas/aceptar", s.project(s.tareaAceptar))
	p.HandleFunc("POST /{org}/{proj}/tareas/retirar", s.project(s.tareaRetirar))
	p.HandleFunc("POST /{org}/{proj}/tareas/retencion", s.project(s.tareaRetencion))
}

// Estado de la aceptación de una tarea con secretos o que corre sola.
const (
	acceptNone    = "falta"
	acceptChanged = "cambio"
	acceptCurrent = "vigente"
	acceptStale   = "codigo" // la definición es la aceptada, pero el código que ejecuta donde hay secretos, no
)

// TareaRow es una tarea en la pestaña.
type TareaRow struct {
	Def         tasks.Definition
	When        string
	Fingerprint string
	Accept      string     // acceptNone, acceptChanged, acceptStale o acceptCurrent: toda tarea se puede aceptar
	Hold        tasks.Hold // lo que espera aprobación donde hay secretos
	Accepted    tasks.Acceptance
	Last        *tasks.LastRun // solo para miembros
	CanRun      bool
	Badge       string // lo que se pega en un README; solo en un proyecto público
}

// TareasVM es la pestaña «Tareas».
type TareasVM struct {
	Page
	Ref       ProjectRef
	Tx        uint64
	Rows      []TareaRow
	NoSupport bool   // este jig todavía no sabe de tareas
	Problem   string // por qué no se pueden leer
	CanAdmin  bool
	Member    bool
}

// TareasSecretosVM es la pantalla de secretos y máquinas.
type TareasSecretosVM struct {
	Page
	Ref       ProjectRef
	Secrets   []tasks.SecretInfo
	Machines  []tasks.RunnerInfo
	Missing   []string // nombrados por alguna tarea y sin guardar
	NoSupport bool
	Retention tasks.Retention
}

// loadTasks lee las tareas de la punta. problem es la frase que se enseña si no se puede.
func (s *Server) loadTasks(ctx context.Context, p store.Project) (defs tasks.Defs, noSupport bool, problem string) {
	if s.jd == nil || p.JigdUnlinkedName != nil {
		return defs, false, "Este proyecto no está enlazado con jig: no hay de dónde leer las tareas."
	}
	defs, err := tasks.Load(ctx, s.jd, p.JigdProject, 0)
	if err == nil {
		return defs, false, ""
	}
	if errors.Is(err, tasks.ErrNoSupport) {
		return defs, true, ""
	}
	// Un jig.toml que no se lee vuelve como argumento no válido, con su línea: es del proyecto y se enseña.
	var je *jigd.Error
	if errors.As(err, &je) && je.Code == "InvalidArgument" && !je.NotJig {
		return defs, false, "jig no pudo leer jig.toml: " + je.Message
	}
	slog.WarnContext(ctx, "tareas: no se pudieron leer", "proyecto", p.Slug, "error", err)
	return defs, false, "No podemos leer las tareas ahora. Vuelve a cargar en unos segundos."
}

// groupText dice qué pasa con la segunda del grupo de concurrencia.
func groupText(d tasks.Definition) string {
	then := "la segunda espera su turno"
	if d.ReplaceWaiting {
		then = "la nueva sustituye a la que espera turno"
	}
	return "Grupo «" + d.Group() + "»: " + then + "."
}

// taskBadgeMarkdown es la insignia de una tarea enlazada a sus ejecuciones.
func taskBadgeMarkdown(baseURL string, ref ProjectRef, task string) string {
	base := strings.TrimRight(baseURL, "/") + ref.Base()
	return "[![" + task + "](" + base + "/insignia/tarea/" + task + ".svg)](" + base + "/tareas/ejecuciones?tarea=" + task + ")"
}

// whenText dice en una frase cuándo corre una tarea.
func whenText(d tasks.Definition) string {
	when := []string{"A mano"}
	if slices.Contains(d.On, tasks.EventLand) {
		when = append(when, "al entrar un cambio")
	}
	if slices.Contains(d.On, tasks.EventGreen) {
		when = append(when, "cuando avanza el verde")
	}
	if slices.Contains(d.On, tasks.EventRelease) {
		when = append(when, "al publicar una versión")
	}
	if d.At != "" {
		days := "cada día"
		if len(d.Days) > 0 {
			names := map[string]string{"mon": "lunes", "tue": "martes", "wed": "miércoles", "thu": "jueves", "fri": "viernes", "sat": "sábados", "sun": "domingos"}
			var l []string
			for _, k := range []string{"mon", "tue", "wed", "thu", "fri", "sat", "sun"} {
				if slices.Contains(d.Days, k) {
					l = append(l, names[k])
				}
			}
			days = "los " + strings.Join(l, ", ")
		}
		when = append(when, days+" a las "+d.At+" UTC")
	}
	return strings.Join(when, "; ")
}

func (s *Server) tareasPage(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	ctx := r.Context()
	pg, err := s.dbPage(ctx, ref, u, "tareas", "Tareas", Crumb{Label: "Tareas"})
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos abrir las tareas", "Es un fallo nuestro; inténtalo de nuevo.")
		return
	}
	if kind, msg := s.avisoTake(w, r); msg != "" {
		pg.FlashKind, pg.Flash = kind, msg
	}
	actor := actorOf(u)
	vm := TareasVM{Page: pg, Ref: ref, CanAdmin: s.taskSecrets.CanAdmin(ctx, actor, ref.Project)}
	vm.Member = u != nil && s.authz.Member(ctx, actor, authz.ProjectRes(ref.Project))
	defs, noSupport, problem := s.loadTasks(ctx, ref.Project)
	vm.Tx, vm.NoSupport, vm.Problem = defs.Tx, noSupport, problem

	accepts := map[string]tasks.Acceptance{}
	last := map[string]tasks.LastRun{}
	if len(defs.Tasks) > 0 {
		if accepts, err = s.taskSecrets.Acceptances(ctx, ref.Project.ID); err != nil {
			s.fail(w, r, http.StatusInternalServerError, "No pudimos abrir las tareas", err.Error())
			return
		}
		if vm.Member && s.taskRuns != nil { // las ejecuciones son de miembros, también en un proyecto público
			if last, err = s.taskRuns.Latest(ctx, ref.Project); err != nil {
				s.fail(w, r, http.StatusInternalServerError, "No pudimos abrir las tareas", err.Error())
				return
			}
		}
	}
	public := s.canView(ctx, ref.Project, nil)
	for _, d := range defs.Tasks {
		row := TareaRow{Def: d, When: whenText(d), Fingerprint: d.Fingerprint()}
		if public && tasks.ValidName(d.Name) {
			row.Badge = taskBadgeMarkdown(s.cfg.BaseURL, ref, d.Name)
		}
		a, ok := accepts[d.Name]
		switch {
		case !ok:
			row.Accept = acceptNone
		case a.Covers(d):
			row.Accept, row.Accepted = acceptCurrent, a
		default:
			row.Accept, row.Accepted = acceptChanged, a
		}
		if runs := s.TaskRuns(); runs != nil && d.Problem == "" {
			if row.Hold, err = runs.Clearance(ctx, ref.Project, d, defs.Tx); err != nil {
				s.fail(w, r, http.StatusInternalServerError, "No pudimos abrir las tareas", "No pudimos comprobar qué está aprobado; vuelve a cargar.")
				return
			}
			if row.Hold.Waiting() && row.Accept == acceptCurrent {
				row.Accept = acceptStale
			}
		}
		if l, ok := last[d.Name]; ok {
			row.Last = &l
		}
		row.CanRun = s.taskRuns != nil && !ref.Project.ArchivedAt.Valid && d.Problem == "" && !row.Hold.Waiting() && (!d.HasSecrets() || row.Accept == acceptCurrent) &&
			s.taskSecrets.CanRun(ctx, actor, ref.Project, d)
		vm.Rows = append(vm.Rows, row)
	}
	s.render(w, r, http.StatusOK, tareasPagina(vm))
}

// Lo que la tarea no hace mientras nadie que administra la acepte.
func acceptMissing(d tasks.Definition) string {
	switch {
	case !d.HasSecrets() && !d.Automatic():
		return "Un agente (o quien use jh o la API) no la ejecuta hasta que alguien que administra la acepte."
	case !d.HasSecrets():
		return "Corre sola: no se lanza hasta que alguien que administra la acepte."
	case d.Automatic():
		return "Usa secretos y corre sola: ni se lanza ni los recibe hasta que alguien que administra la acepte."
	}
	return "Usa secretos: no los recibe hasta que alguien que administra la acepte."
}

// acceptGrants es lo que se concede al aceptar.
func acceptGrants(d tasks.Definition) string {
	switch {
	case !d.HasSecrets() && !d.Automatic():
		return "Al aceptar, un agente que pueda entrar cambios podrá ejecutarla en las máquinas del proyecto, sobre la punta y con los parámetros que declara."
	case !d.HasSecrets():
		return "Al aceptar, se lanzará sola en las máquinas del proyecto, y un agente que pueda entrar cambios podrá ejecutarla."
	case d.Automatic():
		return "Al aceptar, se lanzará sola, y esta orden y todo lo que ejecute podrá leer esos secretos en una máquina autorizada."
	}
	return "Al aceptar, esta orden y todo lo que ejecute podrá leer esos secretos en una máquina autorizada."
}

const acceptScripts = "Sin secretos en las máquinas, la aceptación cubre lo escrito en jig.toml, no los guiones ni los archivos que la orden llame: un cambio en ellos corre sin volver a pedirla."

// watchText dice qué se vigila de una tarea que corre donde hay secretos.
func watchText(d tasks.Definition) string {
	if len(d.Paths) == 0 {
		return "Se vigila todo el árbol: cualquier cambio en el proyecto vuelve a pedir la aprobación."
	}
	return "Se vigilan jig.toml (esta tarea) y estas rutas: " + strings.Join(d.Paths, ", ") + ". Lo demás que la orden llame corre sin volver a pedirla."
}

// holdDiff es la comparación entre lo último aprobado y lo que se ve.
func holdDiff(vm TareasVM, row TareaRow) string {
	return vm.Ref.Base() + "/comparar/@" + strconv.FormatUint(row.Hold.Since, 10) + "..@" + strconv.FormatUint(vm.Tx, 10)
}

// gatedTask dice si la tarea se aprueba con su código.
func gatedTask(row TareaRow) bool { return row.Def.HasSecrets() || row.Hold.Waiting() }

// tareaAdmin comprueba que quien pide administra el proyecto. Si no, ya respondió.
func (s *Server) tareaAdmin(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) (authz.Actor, bool) {
	if u == nil {
		s.toLogin(w, r)
		return authz.Actor{}, false
	}
	actor := authz.ActorOf(*u)
	if !s.taskSecrets.CanAdmin(r.Context(), actor, ref.Project) {
		s.fail(w, r, http.StatusForbidden, "Los secretos de las tareas son de quien administra", "Pide el rol de mantenedor a quien es dueño del proyecto.")
		return authz.Actor{}, false
	}
	return actor, true
}

func (s *Server) tareasSecretos(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	actor, ok := s.tareaAdmin(w, r, ref, u)
	if !ok {
		return
	}
	ctx := r.Context()
	pg, err := s.dbPage(ctx, ref, u, "tareas", "Secretos de las tareas",
		Crumb{Label: "Tareas", Href: ref.Base() + "/tareas"}, Crumb{Label: "Secretos"})
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos abrir los secretos", "Es un fallo nuestro; inténtalo de nuevo.")
		return
	}
	if kind, msg := s.avisoTake(w, r); msg != "" {
		pg.FlashKind, pg.Flash = kind, msg
	}
	vm := TareasSecretosVM{Page: pg, Ref: ref}
	if vm.Secrets, err = s.taskSecrets.List(ctx, actor, ref.Project); err == nil {
		vm.Machines, err = s.taskSecrets.Runners(ctx, actor, ref.Project)
	}
	if err == nil {
		vm.Retention, err = s.taskSecrets.Retention(ctx, ref.Project.ID)
	}
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos abrir los secretos", err.Error())
		return
	}
	defs, noSupport, _ := s.loadTasks(ctx, ref.Project)
	vm.NoSupport = noSupport
	have := map[string]bool{}
	for _, sec := range vm.Secrets {
		have[sec.Name] = true
	}
	for _, d := range defs.Tasks {
		for _, n := range d.Secrets {
			if !have[n] && tasks.CheckSecretName(n) == nil {
				have[n] = true
				vm.Missing = append(vm.Missing, n)
			}
		}
	}
	slices.Sort(vm.Missing)
	s.render(w, r, http.StatusOK, tareasSecretosPagina(vm))
}

// tareaError pasa los errores que la persona puede resolver a avisos; el resto queda como fallo nuestro (finish).
func tareaError(err error) error {
	for _, e := range []error{tasks.ErrAdminOnly, tasks.ErrSecretName, tasks.ErrSecretValue, tasks.ErrTooManySecrets, tasks.ErrNoSuchSecret,
		tasks.ErrDefinitionChanged, tasks.ErrNoSuchRunner, tasks.ErrRetention} {
		if errors.Is(err, e) {
			return errString(capitalize(e.Error()) + ".")
		}
	}
	return err
}

func (s *Server) tareaSecretoGuardar(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	actor, ok := s.tareaAdmin(w, r, ref, u)
	if !ok {
		return
	}
	to := ref.Base() + "/tareas/secretos"
	// Un valor de 32 KiB codificado en el formulario pasa de los 64 KiB de formOrFail; cabe en el tope de la web.
	r.Body = http.MaxBytesReader(w, r.Body, bodyLimitWeb)
	if err := r.ParseForm(); err != nil {
		s.finish(w, r, to, tareaError(tasks.ErrSecretValue), "")
		return
	}
	// El valor no se recorta ni vuelve a la página, al aviso ni al registro. Se llama «secreto» para que el navegador nunca
	// guarde copia de él (web/src/js/conserva.js).
	err := s.taskSecrets.Set(r.Context(), actor, ref.Project, formVal(r, "nombre"), r.PostFormValue("secreto"), clientIP(r))
	s.finish(w, r, to, tareaError(err), "Secreto guardado. No se puede volver a ver.")
}

func (s *Server) tareaSecretoBorrar(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	actor, ok := s.tareaAdmin(w, r, ref, u)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	err := s.taskSecrets.Delete(r.Context(), actor, ref.Project, formVal(r, "nombre"), clientIP(r))
	s.finish(w, r, ref.Base()+"/tareas/secretos", tareaError(err), "Secreto borrado.")
}

func (s *Server) tareaRetencion(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	actor, ok := s.tareaAdmin(w, r, ref, u)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	runDays, errRuns := strconv.Atoi(formVal(r, "ejecuciones"))
	fileDays, errFiles := strconv.Atoi(formVal(r, "archivos"))
	err := tasks.ErrRetention
	if errRuns == nil && errFiles == nil {
		err = s.taskSecrets.SetRetention(r.Context(), actor, ref.Project, tasks.Retention{RunDays: runDays, FileDays: fileDays}, clientIP(r))
	}
	s.finish(w, r, ref.Base()+"/tareas/secretos", tareaError(err), "Guardado. Lo que ya pasó del plazo se borra en menos de una hora.")
}

func (s *Server) tareaMaquina(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	actor, ok := s.tareaAdmin(w, r, ref, u)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	allow := formVal(r, "secretos") == "si"
	id, err := uuid.Parse(formVal(r, "maquina"))
	if err != nil {
		err = tasks.ErrNoSuchRunner
	} else {
		err = s.taskSecrets.AllowRunner(r.Context(), actor, ref.Project, id, allow, clientIP(r))
	}
	done := "Esa máquina ya no recibe secretos."
	if allow {
		done = "Esa máquina puede recibir los secretos de las tareas aceptadas."
	}
	s.finish(w, r, ref.Base()+"/tareas/secretos", tareaError(err), done)
}

func (s *Server) tareaAceptar(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	actor, ok := s.tareaAdmin(w, r, ref, u)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	to := ref.Base() + "/tareas"
	ctx := r.Context()
	defs, noSupport, problem := s.loadTasks(ctx, ref.Project)
	if noSupport {
		problem = "Este jig todavía no sabe de tareas."
	}
	if problem != "" {
		s.finish(w, r, to, errString(problem), "")
		return
	}
	d, found := defs.Find(formVal(r, "tarea"))
	runs := s.TaskRuns()
	seen, err := strconv.ParseUint(formVal(r, "tx"), 10, 64)
	if !found || d.Problem != "" || runs == nil || err != nil {
		s.finish(w, r, to, tareaError(tasks.ErrDefinitionChanged), "")
		return
	}
	// Se aprueba el @N que la persona tenía delante, no el de ahora.
	err = runs.Approve(ctx, actor, ref.Project, d.Name, seen, formVal(r, "huella"), clientIP(r))
	s.finish(w, r, to, tareaError(err), "Aceptaste «"+d.Name+"» como está en @"+strconv.FormatUint(seen, 10)+". Si cambia, se vuelve a pedir.")
}

func (s *Server) tareaRetirar(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	actor, ok := s.tareaAdmin(w, r, ref, u)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	unaccept := s.taskSecrets.Unaccept
	if runs := s.TaskRuns(); runs != nil {
		unaccept = runs.Unaccept // además se lo cuenta a quien la estaba esperando
	}
	err := unaccept(r.Context(), actor, ref.Project, formVal(r, "tarea"), clientIP(r))
	s.finish(w, r, ref.Base()+"/tareas", tareaError(err), "Retiraste la aceptación: la tarea ya no corre sola ni recibe secretos.")
}
