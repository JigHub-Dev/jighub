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
	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/tasks"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vrevision"
)

// Tareas en runners (docs/diseno/TAREAS-EN-RUNNERS.md): la pestaña «Tareas» y la de sus secretos. Las ejecuciones están en
// ejecuciones.go.

func init() {
	for k, v := range map[string]string{
		audit.TaskSecretSet:        "Guardó un secreto de tareas",                                           // idioma: no (etiquetas de auditoría, en vbase)
		audit.TaskSecretDeleted:    "Borró un secreto de tareas",                                            // idioma: no (etiquetas de auditoría, en vbase)
		audit.TaskAccepted:         "Aceptó la definición de una tarea",                                     // idioma: no (etiquetas de auditoría, en vbase)
		audit.TaskUnaccepted:       "Retiró la aceptación de una tarea",                                     // idioma: no (etiquetas de auditoría, en vbase)
		audit.TaskRunnerAllowed:    "Autorizó a una máquina a recibir secretos",                             // idioma: no (etiquetas de auditoría, en vbase)
		audit.TaskRunnerDisallowed: "Quitó a una máquina los secretos",                                      // idioma: no (etiquetas de auditoría, en vbase)
		audit.TaskSecretsDelivered: "Entregó secretos a una máquina",                                        // idioma: no (etiquetas de auditoría, en vbase)
		audit.TaskRunRequested:     "Pidió ejecutar una tarea",                                              // idioma: no (etiquetas de auditoría, en vbase)
		audit.TaskRunCanceled:      "Canceló la ejecución de una tarea",                                     // idioma: no (etiquetas de auditoría, en vbase)
		audit.TaskRunDeleted:       "Borró una ejecución de una tarea",                                      // idioma: no (etiquetas de auditoría, en vbase)
		audit.TaskRetentionSet:     "Cambió cuánto se guardan las ejecuciones de tareas",                    // idioma: no (etiquetas de auditoría, en vbase)
		audit.TaskRunsFreed:        "Liberó espacio borrando ejecuciones de tareas antiguas o sus archivos", // idioma: no (etiquetas de auditoría, en vbase)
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
		return defs, false, textos.RevisionTroncoSinJig.T(ctx)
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
		return defs, false, textos.RevisionTroncoJigToml.T(ctx, je.Message)
	}
	slog.WarnContext(ctx, "tareas: no se pudieron leer", "proyecto", p.Slug, "error", err)
	return defs, false, textos.RevisionTroncoNoLeerTareas.T(ctx)
}

// taskBadgeMarkdown es la insignia de una tarea enlazada a sus ejecuciones.
func taskBadgeMarkdown(baseURL string, ref vbase.ProjectRef, task string) string {
	base := strings.TrimRight(baseURL, "/") + ref.Base()
	return "[![" + task + "](" + base + "/insignia/tarea/" + task + ".svg)](" + base + "/tareas/ejecuciones?tarea=" + task + ")"
}

// whenText dice en una frase cuándo corre una tarea.
func whenText(ctx context.Context, d tasks.Definition) string {
	when := []string{textos.RevisionTroncoAMano.T(ctx)}
	if slices.Contains(d.On, tasks.EventLand) {
		when = append(when, textos.RevisionTroncoAlEntrar.T(ctx))
	}
	if slices.Contains(d.On, tasks.EventGreen) {
		when = append(when, textos.RevisionTroncoAlAvanzarVerde.T(ctx))
	}
	if slices.Contains(d.On, tasks.EventRelease) {
		when = append(when, textos.RevisionTroncoAlPublicar.T(ctx))
	}
	if d.At != "" {
		days := textos.RevisionTroncoCadaDia.T(ctx)
		if len(d.Days) > 0 {
			names := map[string]idioma.Texto{"mon": textos.RevisionTroncoLunes, "tue": textos.RevisionTroncoMartes, "wed": textos.RevisionTroncoMiercoles, "thu": textos.RevisionTroncoJueves, "fri": textos.RevisionTroncoViernes, "sat": textos.RevisionTroncoSabados, "sun": textos.RevisionTroncoDomingos}
			var l []string
			for _, k := range []string{"mon", "tue", "wed", "thu", "fri", "sat", "sun"} {
				if slices.Contains(d.Days, k) {
					l = append(l, names[k].T(ctx))
				}
			}
			days = textos.RevisionTroncoLosDias.T(ctx, strings.Join(l, ", "))
		}
		when = append(when, textos.RevisionTroncoALas.T(ctx, days, d.At))
	}
	return strings.Join(when, "; ")
}

func (s *Server) tareasPage(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	ctx := r.Context()
	pg, err := s.dbPage(ctx, ref, u, "tareas", textos.BarraTareas.T(ctx), vbase.Crumb{Label: textos.BarraTareas.T(ctx)})
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.RevisionTroncoNoAbrirTareas.T(ctx), textos.RevisionTroncoFalloNuestro.T(ctx))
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
			s.fail(w, r, http.StatusInternalServerError, textos.RevisionTroncoNoAbrirTareas.T(ctx), err.Error())
			return
		}
		if vm.Member && s.taskRuns != nil { // las ejecuciones son de miembros, también en un proyecto público
			if last, err = s.taskRuns.Latest(ctx, ref.Project); err != nil {
				s.fail(w, r, http.StatusInternalServerError, textos.RevisionTroncoNoAbrirTareas.T(ctx), err.Error())
				return
			}
		}
	}
	public := s.canView(ctx, ref.Project, nil)
	if runs := s.TaskRuns(); vm.Member && runs != nil {
		if vm.NoMachine, err = runs.NoMachines(ctx, ref.Project, defs.Tasks); err != nil {
			s.fail(w, r, http.StatusInternalServerError, textos.RevisionTroncoNoAbrirTareas.T(ctx), err.Error())
			return
		}
	}
	for _, d := range defs.Tasks {
		row := vrevision.TareaRow{Def: d, When: whenText(ctx, d), Fingerprint: d.Fingerprint()}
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
				s.fail(w, r, http.StatusInternalServerError, textos.RevisionTroncoNoAbrirTareas.T(ctx), textos.RevisionTroncoNoComprobarAprobado.T(ctx))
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
		s.fail(w, r, http.StatusForbidden, textos.RevisionTroncoSoloAdministra.T(r.Context()), textos.RevisionTroncoPideRol.T(r.Context()))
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
	pg, err := s.dbPage(ctx, ref, u, "tareas", textos.RevisionTroncoSecretosDeTareas.T(ctx),
		vbase.Crumb{Label: textos.BarraTareas.T(ctx), Href: ref.Base() + "/tareas"}, vbase.Crumb{Label: textos.RevisionTroncoSecretos.T(ctx)})
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.RevisionTroncoNoAbrirSecretos.T(ctx), textos.RevisionTroncoFalloNuestro.T(ctx))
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
		s.fail(w, r, http.StatusInternalServerError, textos.RevisionTroncoNoAbrirSecretos.T(ctx), err.Error())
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
func tareaError(ctx context.Context, err error) error {
	for _, e := range []error{tasks.ErrAdminOnly, tasks.ErrSecretName, tasks.ErrSecretValue, tasks.ErrTooManySecrets, tasks.ErrNoSuchSecret,
		tasks.ErrDefinitionChanged, tasks.ErrNoSuchRunner, tasks.ErrRetention} {
		if errors.Is(err, e) {
			return errString(vbase.Capitalize(idioma.Mensaje(ctx, e)) + ".")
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
		s.finish(w, r, to, tareaError(r.Context(), tasks.ErrSecretValue), "")
		return
	}
	// El valor no se recorta ni vuelve a la página, al aviso ni al registro. Se llama «secreto» para que el navegador nunca
	// guarde copia de él (web/src/js/conserva.js).
	err := s.taskSecrets.Set(r.Context(), actor, ref.Project, formVal(r, "nombre"), r.PostFormValue("secreto"), clientIP(r))
	s.finish(w, r, to, tareaError(r.Context(), err), textos.RevisionTroncoSecretoGuardado.T(r.Context()))
}

func (s *Server) tareaSecretoBorrar(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	actor, ok := s.tareaAdmin(w, r, ref, u)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	err := s.taskSecrets.Delete(r.Context(), actor, ref.Project, formVal(r, "nombre"), clientIP(r))
	s.finish(w, r, ref.Base()+"/tareas/secretos", tareaError(r.Context(), err), textos.RevisionTroncoSecretoBorrado.T(r.Context()))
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
	s.finish(w, r, ref.Base()+"/tareas/secretos", tareaError(r.Context(), err), textos.RevisionTroncoPlazosGuardados.T(r.Context()))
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
	done := textos.RevisionTroncoMaquinaYaNo.T(r.Context())
	if allow {
		done = textos.RevisionTroncoMaquinaPuede.T(r.Context())
	}
	s.finish(w, r, ref.Base()+"/tareas/secretos", tareaError(r.Context(), err), done)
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
		problem = textos.RevisionTroncoJigSinTareas.T(ctx)
	}
	if problem != "" {
		s.finish(w, r, to, errString(problem), "")
		return
	}
	d, found := defs.Find(formVal(r, "tarea"))
	runs := s.TaskRuns()
	seen, err := strconv.ParseUint(formVal(r, "tx"), 10, 64)
	if !found || d.Problem != "" || runs == nil || err != nil {
		s.finish(w, r, to, tareaError(ctx, tasks.ErrDefinitionChanged), "")
		return
	}
	// Se aprueba el @N que la persona tenía delante, no el de ahora.
	err = runs.Approve(ctx, actor, ref.Project, d.Name, seen, formVal(r, "huella"), clientIP(r))
	s.finish(w, r, to, tareaError(ctx, err), textos.RevisionTroncoAceptaste.T(ctx, d.Name, seen))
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
	s.finish(w, r, ref.Base()+"/tareas", tareaError(r.Context(), err), textos.RevisionTroncoRetiraste.T(r.Context()))
}
