package web

// «Nuevo plan»: un trabajo y sus tareas escritas como texto (internal/plantexto), con vista previa, por el mismo servicio que
// la API, el MCP y «jh» (issues.CreatePlan). Pide lo mismo: comentar, gestionar issues y, para la cola, ser una persona.
// «Partir en tareas» (…/{n}/plan) es lo mismo sobre un issue abierto que ya existe: las tareas cuelgan de él y él no cambia.

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/idioma"
	"jighub/internal/issues"
	"jighub/internal/jigd"
	"jighub/internal/labels"
	"jighub/internal/md"
	"jighub/internal/plantexto"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vtrabajo"
)

func init() {
	avisoDeIssues("plan-creado", "ok", textos.IssuesNAvisoPlanCreado)
}

// planTurns pone en fila los envíos iguales del formulario: el segundo de un doble clic espera al primero y encuentra lo creado.
var planTurns [16]sync.Mutex

// planSentFor es cuánto se recuerda lo que creó un envío.
const planSentFor = time.Hour

// planSent es con lo que se recuerda un envío: quién, dónde, qué formulario (su campo «envio») y qué pedía, así que volver atrás
// y cambiar algo crea otro plan.
func planSent(u store.User, ref vbase.ProjectRef, vm vtrabajo.IssuePlanVM) (string, *sync.Mutex) {
	sum := sha256.Sum256(fmt.Appendf(nil, "%s\x00%s\x00%d\x00%q\x00%q\x00%q\x00%q\x00%t", u.ID, ref.Project.ID, vm.Under, vm.Key, vm.PlanTitle, vm.PlanBody,
		vm.PlanText, vm.Queue))
	return "plan-enviado:" + hex.EncodeToString(sum[:]), &planTurns[int(sum[0])%len(planTurns)]
}

// planCreated lleva al issue padre del plan.
func (s *Server) planCreated(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, parent int) {
	s.setFlash(w, "plan-creado")
	http.Redirect(w, r, vbase.IssueBase(ref, parent), http.StatusSeeOther)
}

// planBlank dice si el proyecto admite issues sin plantilla, que es como nacen los de un plan; si no, ya respondió.
func (s *Server) planBlank(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) bool {
	if s.catalogFor(r.Context(), ref, u).BlankEnabled {
		return true
	}
	s.fail(w, r, http.StatusUnprocessableEntity, textos.IssuesNExigePlantilla.T(r.Context()), textos.IssuesNPlanSinPlantilla.T(r.Context()))
	return false
}

// planUnder es el issue que parte esta dirección (…/{n}/plan), o nil en «Nuevo plan». Si no vale, ya respondió.
func (s *Server) planUnder(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef) (*issues.Issue, bool) {
	if r.PathValue("n") == "" {
		return nil, true
	}
	i, ok := s.issueOf(w, r, ref)
	if !ok {
		return nil, false
	}
	if !i.Open() {
		s.fail(w, r, http.StatusUnprocessableEntity, textos.IssuesNIssueCerradoTitulo.T(r.Context()), textos.IssuesNReabreloPartir.T(r.Context()))
		return nil, false
	}
	return &i, true
}

func (s *Server) planVM(ctx context.Context, ref vbase.ProjectRef, u *store.User, under *issues.Issue) (vtrabajo.IssuePlanVM, error) {
	title, crumbs := textos.IssuesNNuevoPlan.T(ctx), []vbase.Crumb{{Label: textos.IssuesNNuevoPlan.T(ctx)}}
	if under != nil {
		title = textos.IssuesNPartirTareas.T(ctx)
		crumbs = []vbase.Crumb{{Label: "#" + vbase.Nstr(under.Number), Href: vbase.IssueBase(ref, under.Number)}, {Label: title}}
	}
	pg, err := s.issuePage0(ctx, ref, u, title, crumbs...)
	vm := vtrabajo.IssuePlanVM{Page: pg, Base: ref.Base() + "/issues", CanQueue: u.Kind != "agent", Key: rand.Text()}
	if under != nil {
		vm.Under, vm.UnderTitle = under.Number, under.Title
	}
	return vm, err
}

func (s *Server) issuePlanNew(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	ctx := r.Context()
	if u == nil {
		s.toLogin(w, r)
		return
	}
	if perms := s.issuePerms(ctx, u, ref); !perms.Comment || !perms.Triage {
		s.deny(w, r, ref)
		return
	}
	if !s.planBlank(w, r, ref, u) {
		return
	}
	under, ok := s.planUnder(w, r, ref)
	if !ok {
		return
	}
	vm, err := s.planVM(ctx, ref, u, under)
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	if kind, text := s.takeIssueFlash(w, r); text != "" {
		vm.Flash, vm.FlashKind = text, kind
	}
	s.render(w, r, http.StatusOK, vtrabajo.IssuePlanView(vm))
}

// issuePlanSubmit enseña lo que se creará («ver») o lo crea («crear»). Comentar y sus frenos ya los miró s.writer.
func (s *Server) issuePlanSubmit(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	ctx := r.Context()
	if !s.can(ctx, &u, authz.ProjectLand, ref) {
		s.deny(w, r, ref)
		return
	}
	if !s.planBlank(w, r, ref, &u) {
		return
	}
	if err := r.ParseForm(); err != nil {
		s.fail(w, r, http.StatusRequestEntityTooLarge, textos.IssuesNNoSeCreoPlan.T(r.Context()), textos.IssuesNTextoPasaFormulario.T(r.Context()))
		return
	}
	under, ok := s.planUnder(w, r, ref)
	if !ok {
		return
	}
	vm, err := s.planVM(ctx, ref, &u, under)
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	vm.PlanTitle, vm.PlanBody, vm.PlanText = r.PostFormValue("titulo"), r.PostFormValue("texto"), r.PostFormValue("tareas")
	vm.Queue = r.PostFormValue("cola") == "si"
	create := r.PostFormValue("accion") == "crear"
	// Un doble clic manda dos veces lo mismo y sin JavaScript nada lo frena en el navegador. Sin «envio» no hay qué reconocer.
	sent, unlock := "", func() {}
	if envio := r.PostFormValue("envio"); envio != "" {
		vm.Key = envio
		if create {
			key, turn := planSent(u, ref, vm)
			turn.Lock()
			sent, unlock = key, sync.OnceFunc(turn.Unlock)
			defer unlock()
			if parent, ok := peek[int](s.cache, sent); ok {
				unlock()
				s.planCreated(w, r, ref, parent)
				return
			}
		}
	}
	if create {
		// El navegador corta el primer envío al mandar el segundo: lo empezado termina y queda recordado.
		var cancel context.CancelFunc
		ctx, cancel = jigd.Uncut(ctx)
		defer cancel()
	}
	in, err := s.readPlan(ctx, ref, &vm)
	if err != nil {
		unlock()
		if !s.overLimit(w, r, err) {
			s.logErr(r, err)
			s.fail(w, r, http.StatusInternalServerError, textos.IssuesNNoComprobarPlan.T(r.Context()), textos.IssuesNFalloVuelve.T(r.Context()))
		}
		return
	}
	if len(vm.Problems) > 0 {
		unlock()
		s.render(w, r, http.StatusUnprocessableEntity, vtrabajo.IssuePlanView(vm))
		return
	}
	if !create {
		s.render(w, r, http.StatusOK, vtrabajo.IssuePlanView(vm))
		return
	}
	made, err := s.issues.CreatePlan(ctx, convProject(ref), convActor(u), in)
	if err == nil && sent != "" {
		s.cache.put(sent, made.Parent, planSentFor)
	}
	unlock()
	if err != nil {
		if s.overLimit(w, r, err) {
			return
		}
		msg := textos.IssuesEMensaje(ctx, err)
		if !planRefusal(err) {
			s.logErr(r, err)
			msg = textos.IssuesNNoCrearPlan.T(ctx)
		}
		vm.Problems = []string{msg}
		s.render(w, r, http.StatusUnprocessableEntity, vtrabajo.IssuePlanView(vm))
		return
	}
	s.planCreated(w, r, ref, made.Parent)
}

// planRefusal dice si el error explica por sí mismo por qué no se creó.
func planRefusal(err error) bool {
	for _, known := range []error{issues.ErrPlan, issues.ErrDepth, issues.ErrQueuePerson, issues.ErrQueueFull, issues.ErrTitle, issues.ErrSectionOff,
		conv.ErrHeldConversion, conv.ErrTooLong, labels.ErrNotFound} {
		if errors.Is(err, known) {
			return true
		}
	}
	return false
}

// readPlan comprueba lo escrito sin crear nada: deja en vm lo que lo impide y la vista previa y devuelve el plan. El error es
// no haber podido comprobar.
func (s *Server) readPlan(ctx context.Context, ref vbase.ProjectRef, vm *vtrabajo.IssuePlanVM) (issues.PlanInput, error) {
	p := convProject(ref)
	plan, problems := plantexto.Parse(vm.PlanText)
	unread := map[int]bool{} // líneas que no se entendieron: no se les busca nada más
	for _, x := range problems {
		unread[x.Line] = true
	}
	whole := func(msg string) { problems = append(problems, plantexto.Problem{Msg: msg}) }
	in := issues.PlanInput{Under: vm.Under, Title: strings.TrimSpace(vm.PlanTitle), Body: strings.TrimSpace(vm.PlanBody)}
	if vm.Under > 0 {
		if plan.Title != "" || plan.Body != "" {
			whole(textos.IssuesNPlanYaTiene.T(ctx))
		}
		plan.Title, plan.Body = "", ""
	}
	if plan.Title != "" {
		if in.Title != "" {
			whole(textos.IssuesNPlanTituloCampo.T(ctx))
		}
		in.Title = plan.Title
	}
	if plan.Body != "" {
		if in.Body != "" {
			whole(textos.IssuesNPlanDescCampo.T(ctx))
		}
		in.Body = plan.Body
	}
	if in.Title == "" && in.Under == 0 {
		whole(textos.IssuesNPlanEscribeTitulo.T(ctx))
	}
	all, err := s.labels.Effective(ctx, p)
	if err != nil {
		return in, err
	}
	known := map[string]bool{}
	for _, l := range all {
		known[strings.ToLower(l.Name)] = true
	}
	position := map[string]int{}
	for k, t := range plan.Tasks {
		position[t.ID] = k + 1
	}
	vm.Rows = nil
	for k, t := range plan.Tasks {
		add := func(msg string) { problems = append(problems, plantexto.Problem{Line: t.Line, Msg: msg}) }
		row := vtrabajo.PlanRowV{N: k + 1, Title: t.Title, Body: t.Body, Labels: strings.Join(t.Labels, ", ")}
		var after []string
		for _, id := range t.BlockedBy {
			after = append(after, vbase.Nstr(position[id]))
		}
		row.After = strings.Join(after, ", ")
		for _, l := range t.Labels {
			if !known[strings.ToLower(l)] {
				add(textos.IssuesNPlanSinEtiqueta.T(ctx, l))
			}
		}
		task := issues.PlanTask{ID: t.ID, Title: t.Title, Body: t.Body, Labels: t.Labels, BlockedBy: t.BlockedBy, Queue: vm.Queue,
			Needs: t.Needs, Folders: t.Folders, Size: t.Size, Level: t.Level}
		if vm.Queue {
			task.Priority = t.Priority
			row.Queue = planQueueText(ctx, t)
		} else if keys := t.QueueKeys(); len(keys) > 0 {
			add(textos.IssuesNPlanSoloCola.T(ctx, strings.Join(keys, ", ")))
		}
		vm.Rows = append(vm.Rows, row)
		in.Tasks = append(in.Tasks, task)
		if unread[t.Line] {
			continue
		}
		// La tarea sola, por las mismas comprobaciones que al crearla: así cada error sale con su línea.
		task.BlockedBy = nil
		if err := issues.CheckPlan(ctx, issues.PlanInput{Title: "x", Tasks: []issues.PlanTask{task}}); err != nil {
			if errors.Is(err, md.ErrUnavailable) {
				return in, err
			}
			add(textos.IssuesEMensaje(ctx, err))
		}
	}
	n := len(in.Tasks)
	if n > issues.PlanMaxTasks {
		whole(textos.IssuesNPlanMaximo.T(ctx, issues.PlanMaxTasks, n))
	}
	switch {
	case !vm.Queue:
	case !vm.CanQueue:
		whole(idioma.Mensaje(ctx, issues.ErrQueuePerson))
	default:
		have, err := s.q.QueueCount(ctx, ref.Project.ID)
		if err != nil {
			return in, err
		}
		limits, err := s.issues.QueueLimits(ctx, p)
		if err != nil {
			return in, err
		}
		if have+int64(n) > int64(limits.Max) {
			whole(textos.IssuesNPlanNoCaben.T(ctx, have, int(limits.Max), n))
		}
	}
	// Con todo lo demás bien, el plan entero: las dependencias y, si es nuevo, el título y el texto del padre.
	if len(problems) == 0 {
		if err := issues.CheckPlan(ctx, in); err != nil {
			if errors.Is(err, md.ErrUnavailable) {
				return in, err
			}
			whole(textos.IssuesEMensaje(ctx, err))
		}
	}
	vm.Problems = nil
	for _, x := range problems {
		msg := x.String()
		if x.Line > 0 {
			msg = textos.IssuesNPlanLinea.T(ctx, vbase.Nstr(x.Line), x.Msg)
		}
		vm.Problems = append(vm.Problems, msg)
	}
	if n > 0 {
		vm.Summary = textos.IssuesNPlanResumenNuevo.T(ctx, in.Title, textos.IssuesNNTareas.T(ctx, n))
		if vm.Under > 0 {
			vm.Summary = textos.IssuesNPlanResumenBajo.T(ctx, textos.IssuesNNTareas.T(ctx, n), vbase.Nstr(vm.Under))
		}
		if vm.Queue {
			vm.Summary += textos.IssuesNEnColaAgentes.T(ctx)
		}
		vm.Summary += "."
	}
	return in, nil
}

// planQueueText es lo que la tarea dirá a la cola.
func planQueueText(ctx context.Context, t plantexto.Task) string {
	priority := t.Priority
	if priority == "" {
		priority = "normal"
	}
	parts := []string{textos.IssuesNPlanPrioridad.T(ctx, priority)}
	if len(t.Needs) > 0 {
		parts = append(parts, textos.IssuesNPlanPide.T(ctx, strings.Join(t.Needs, ", ")))
	}
	if t.Size != "" {
		parts = append(parts, textos.IssuesNPlanTalla.T(ctx, t.Size))
	}
	if t.Level != "" {
		parts = append(parts, textos.IssuesNPlanNivel.T(ctx, t.Level))
	}
	if len(t.Folders) > 0 {
		parts = append(parts, textos.IssuesNPlanCarpetas.T(ctx, strings.Join(t.Folders, ", ")))
	}
	return strings.Join(parts, " · ")
}
