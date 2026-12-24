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
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vrevision"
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
		vbase.AuditLabels[k] = v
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

// taskBadgeMarkdown es la insignia de una tarea enlazada a sus ejecuciones.
func taskBadgeMarkdown(baseURL string, ref vbase.ProjectRef, task string) string {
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

func (s *Server) tareasPage(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	ctx := r.Context()
	pg, err := s.dbPage(ctx, ref, u, "tareas", "Tareas", vbase.Crumb{Label: "Tareas"})
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos abrir las tareas", "Es un fallo nuestro; inténtalo de nuevo.")
		return
	}
	if kind, msg := s.avisoTake(w, r); msg != "" {
		pg.FlashKind, pg.Flash = kind, msg
	}
	actor := actorOf(u)
	vm := vrevision.TareasVM{Page: pg, Ref: ref, CanAdmin: s.taskSecrets.CanAdmin(ctx, actor, ref.Project)}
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
	if runs := s.TaskRuns(); vm.Member && runs != nil {
		if vm.NoMachine, err = runs.NoMachines(ctx, ref.Project, defs.Tasks); err != nil {
			s.fail(w, r, http.StatusInternalServerError, "No pudimos abrir las tareas", err.Error())
			return
		}
	}
	for _, d := range defs.Tasks {
		row := vrevision.TareaRow{Def: d, When: whenText(d), Fingerprint: d.Fingerprint()}
		if public && tasks.ValidName(d.Name) {
			row.Badge = taskBadgeMarkdown(s.cfg.BaseURL, ref, d.Name)
		}
		a, ok := accepts[d.Name]
		switch {
		case !ok:
			row.Accept = vrevision.AcceptNone
		case a.Covers(d):
			row.Accept, row.Accepted = vrevision.AcceptCurrent, a
		default:
			row.Accept, row.Accepted = vrevision.AcceptChanged, a
		}
		if runs := s.TaskRuns(); runs != nil && d.Problem == "" {
			if row.Hold, err = runs.Clearance(ctx, ref.Project, d, defs.Tx); err != nil {
				s.fail(w, r, http.StatusInternalServerError, "No pudimos abrir las tareas", "No pudimos comprobar qué está aprobado; vuelve a cargar.")
				return
			}
			if row.Hold.Waiting() && row.Accept == vrevision.AcceptCurrent {
				row.Accept = vrevision.AcceptStale
			}
		}
		if l, ok := last[d.Name]; ok {
			row.Last = &l
		}
		row.CanRun = s.taskRuns != nil && !ref.Project.ArchivedAt.Valid && d.Problem == "" && !row.Hold.Waiting() && (!d.HasSecrets() || row.Accept == vrevision.AcceptCurrent) &&
			s.taskSecrets.CanRun(ctx, actor, ref.Project, d)
		vm.Rows = append(vm.Rows, row)
	}
	s.render(w, r, http.StatusOK, vrevision.TareasPagina(vm))
}

// tareaAdmin comprueba que quien pide administra el proyecto. Si no, ya respondió.
func (s *Server) tareaAdmin(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) (authz.Actor, bool) {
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

func (s *Server) tareasSecretos(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	actor, ok := s.tareaAdmin(w, r, ref, u)
	if !ok {
		return
	}
	ctx := r.Context()
	pg, err := s.dbPage(ctx, ref, u, "tareas", "Secretos de las tareas",
		vbase.Crumb{Label: "Tareas", Href: ref.Base() + "/tareas"}, vbase.Crumb{Label: "Secretos"})
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos abrir los secretos", "Es un fallo nuestro; inténtalo de nuevo.")
		return
	}
	if kind, msg := s.avisoTake(w, r); msg != "" {
		pg.FlashKind, pg.Flash = kind, msg
	}
	vm := vrevision.TareasSecretosVM{Page: pg, Ref: ref}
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
	s.render(w, r, http.StatusOK, vrevision.TareasSecretosPagina(vm))
}

// tareaError pasa los errores que la persona puede resolver a avisos; el resto queda como fallo nuestro (finish).
func tareaError(err error) error {
	for _, e := range []error{tasks.ErrAdminOnly, tasks.ErrSecretName, tasks.ErrSecretValue, tasks.ErrTooManySecrets, tasks.ErrNoSuchSecret,
		tasks.ErrDefinitionChanged, tasks.ErrNoSuchRunner, tasks.ErrRetention} {
		if errors.Is(err, e) {
			return errString(vbase.Capitalize(e.Error()) + ".")
		}
	}
	return err
}

func (s *Server) tareaSecretoGuardar(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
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

func (s *Server) tareaSecretoBorrar(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	actor, ok := s.tareaAdmin(w, r, ref, u)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	err := s.taskSecrets.Delete(r.Context(), actor, ref.Project, formVal(r, "nombre"), clientIP(r))
	s.finish(w, r, ref.Base()+"/tareas/secretos", tareaError(err), "Secreto borrado.")
}

func (s *Server) tareaRetencion(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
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

func (s *Server) tareaMaquina(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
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

func (s *Server) tareaAceptar(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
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

func (s *Server) tareaRetirar(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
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
