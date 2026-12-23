package web

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/issues"
	"jighub/internal/porque"
	"jighub/internal/store"
)

// La cola de trabajo para agentes en la web (docs/diseno/COLA-DE-AGENTES.md): la ven los miembros; pone y saca quien gestiona
// issues (project.land) y es una persona, que además las ordena; suelta esa misma gente o quien responde por el agente que lo tiene.

func init() {
	auditLabels[audit.QueueAttemptErased] = "Borró el texto de un intento de la cola de agentes"
	auditLabels[audit.QueuePaused] = "Pausó el reparto de la cola de agentes"
	auditLabels[audit.QueueResumed] = "Reanudó el reparto de la cola de agentes"
}

// SweepQueue devuelve a la cola lo que pasó su plazo; lo llama la pasada de fondo (jobs.WithQueueSweep).
func (s *Server) SweepQueue(ctx context.Context) error { return s.issues.SweepQueue(ctx) }

// AgentQueueVM es el dato de la página de la cola de agentes («Cola» a secas es la de land, cola.go).
type AgentQueueVM struct {
	Page
	Base   string // /org/proyecto/issues
	Items  []issues.QueueItem
	Triage bool
	Me     uuid.UUID
	Hours  int // el plazo de lo tomado en este proyecto
	// Pause: el reparto pausado; el valor cero es que se reparte.
	Pause issues.QueuePause
	// Why: por qué no se lleva nadie cada tarea libre (internal/porque).
	Why map[int][]string
	// Stopped: los agentes a los que la cola no da tareas por reversiones (cortacircuitos.go).
	Stopped []issues.BreakerStop
	// Exhausted: los que agotaron sus intentos, con su historia; solo para quien los puede devolver.
	Exhausted []ExhaustedRow
	// CanLimits: puede cambiar el plazo y los topes.
	CanLimits bool
}

// CanRelease dice si a quien mira se le ofrece soltar ese issue.
func (vm AgentQueueVM) CanRelease(i issues.QueueItem) bool {
	is := func(id *uuid.UUID) bool { return id != nil && *id == vm.Me }
	return i.Holder != "" && (vm.Triage || is(i.HolderUser) || is(i.HolderOwner))
}

// issueQueueState es lo que la ficha de un issue dice de la cola a quien lo gestiona.
type issueQueueState struct {
	issues.QueueState
	Cap     issues.QueueCap  // su tope y lo que lleva
	History []issues.Attempt // lo que dejaron quienes lo tuvieron
	// Reverted son los últimos cambios que decían arreglarlo y se revirtieron; RevertedTotal, cuántos hay.
	Reverted      []issues.RevertedTry
	RevertedTotal int
}

func (s *Server) agentQueuePage(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	ctx := r.Context()
	if !s.isMember(ctx, ref.Project, u) {
		s.notFound(w, r)
		return
	}
	pg, err := s.issuePage0(ctx, ref, u, "Cola de agentes", Crumb{Label: "Cola de agentes"})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	if kind, text := s.takeFlash(w, r); text != "" {
		pg.Flash, pg.FlashKind = text, kind
	}
	items, err := s.issues.Queue(ctx, convProject(ref))
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer la cola", err.Error())
		return
	}
	limits, err := s.issues.QueueLimits(ctx, convProject(ref))
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer la cola", err.Error())
		return
	}
	vm := AgentQueueVM{Page: pg, Base: ref.Base() + "/issues", Items: items, Triage: s.can(ctx, u, authz.ProjectLand, ref), Me: u.ID,
		Hours: limits.Hours, Pause: limits.Pause, CanLimits: u.Kind != "agent" && s.can(ctx, u, authz.ProjectSettings, ref)}
	viewer, token := ctxActor(ctx)
	if !token {
		viewer = actorOf(u)
	}
	// Sin los motivos la página sigue sirviendo.
	if vm.Why, err = (porque.Sources{Issues: s.issues, Q: s.q, Authz: s.authz, Limits: s.agentLimits}).Explain(ctx, viewer, ref.Project, convProject(ref), items); err != nil {
		s.logErr(r, err)
	}
	if vm.Stopped, err = s.issues.BreakerStops(ctx, convProject(ref)); err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer la cola", err.Error())
		return
	}
	if vm.Triage {
		for _, i := range items {
			if !i.Exhausted() || i.Changed || len(vm.Exhausted) >= exhaustedShown {
				continue
			}
			history, err := s.issues.Attempts(ctx, convProject(ref), i.Number)
			if err != nil {
				s.fail(w, r, http.StatusInternalServerError, "No pudimos leer la cola", err.Error())
				return
			}
			vm.Exhausted = append(vm.Exhausted, ExhaustedRow{Item: i, History: history})
		}
	}
	s.render(w, r, http.StatusOK, issueQueueView(vm))
}

// exhaustedShown son los agotados que la página enseña con su historia; al devolver unos salen los siguientes.
const exhaustedShown = 30

// ExhaustedRow es un issue que agotó sus intentos, con ellos.
type ExhaustedRow struct {
	Item    issues.QueueItem
	History []issues.Attempt
}

// agentQueueSet pone, cambia la prioridad, ordena o saca.
func (s *Server) agentQueueSet(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	i, ok := s.issueOf(w, r, ref)
	if !ok {
		return
	}
	if u.Kind == "agent" {
		s.done(w, r, ref, "nopuedes", "")
		return
	}
	ctx, p := r.Context(), convProject(ref)
	switch accion := r.PostFormValue("accion"); accion {
	case "sacar":
		s.issueBack(w, r, ref, i, s.issues.Dequeue(ctx, p, i.Number, convActor(u)), "cola-sacado", "cola")
		return
	case "arriba", "abajo", "primero":
		s.issueBack(w, r, ref, i, s.issues.MoveQueued(ctx, p, i.Number, accion), "cola-movido", "cola")
		return
	case "tope":
		limit, err := queueCapForm(r)
		if err == nil {
			err = s.issues.SetQueueCap(ctx, p, i.Number, limit)
		}
		s.issueBack(w, r, ref, i, err, "cola-tope", "cola")
		return
	}
	priority, err := issues.ParsePriority(r.PostFormValue("prioridad"))
	if err == nil {
		var wants issues.QueueWants
		if wants, err = queueWantsForm(r); err == nil {
			err = s.issues.EnqueueAsking(ctx, p, i.Number, u.ID, priority, wants)
		}
	}
	s.issueBack(w, r, ref, i, err, "cola-puesto", "cola")
}

// agentQueuePause pausa o reanuda el reparto. La ruta pide project.land; además, una persona.
func (s *Server) agentQueuePause(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	if u.Kind == "agent" {
		s.done(w, r, ref, "nopuedes", "")
		return
	}
	ctx, p := r.Context(), convProject(ref)
	action, flash := audit.QueuePaused, "cola-pausada"
	var changed bool
	var err error
	if r.PostFormValue("accion") == "reanudar" {
		action, flash = audit.QueueResumed, "cola-reanudada"
		changed, err = s.issues.ResumeQueue(ctx, p)
	} else {
		changed, err = s.issues.PauseQueue(ctx, p, u.ID, r.PostFormValue("motivo"))
	}
	if err != nil {
		if errors.Is(err, issues.ErrQueuePauseReason) {
			s.fail(w, r, http.StatusUnprocessableEntity, "No se pausó", capitalize(err.Error())+".")
			return
		}
		s.logErr(r, err)
		s.fail(w, r, http.StatusInternalServerError, "No se guardó", "Es un fallo nuestro; inténtalo de nuevo.")
		return
	}
	if changed {
		s.audit.Log(ctx, audit.Event{OrgID: &ref.Project.OrgID, Action: action, ResourceKind: "project", ResourceID: ref.Project.ID.String(),
			IP: clientIP(r)}.By(authz.ActorOf(u)))
	}
	s.setFlash(w, flash)
	http.Redirect(w, r, ref.Base()+"/issues/cola", http.StatusSeeOther)
}

// agentQueueRetry devuelve a la cola de una vez los agotados marcados. La ruta pide project.land; además, una persona.
func (s *Server) agentQueueRetry(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	if u.Kind == "agent" {
		s.done(w, r, ref, "nopuedes", "")
		return
	}
	if err := r.ParseForm(); err != nil {
		s.fail(w, r, http.StatusBadRequest, "No se devolvió", "No pudimos leer el formulario.")
		return
	}
	var numbers []int
	for _, v := range r.PostForm["n"] {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			numbers = append(numbers, n)
		}
	}
	res, err := s.issues.RetryExhausted(r.Context(), convProject(ref), numbers, u.ID)
	flash := "cola-devueltos"
	switch {
	case errors.Is(err, issues.ErrQueueRetry):
		flash = "cola-devolver-marca"
	case err != nil:
		s.logErr(r, err)
		s.fail(w, r, http.StatusInternalServerError, "No se guardó", "Es un fallo nuestro; inténtalo de nuevo.")
		return
	case len(res.Failed) > 0:
		flash = "cola-devueltos-parte"
	}
	s.setFlash(w, flash)
	http.Redirect(w, r, ref.Base()+"/issues/cola", http.StatusSeeOther)
}

// queueWantsForm lee a quién le toca el issue; sin un campo (botones que no lo enseñan) se queda lo que pedía.
func queueWantsForm(r *http.Request) (issues.QueueWants, error) {
	var w issues.QueueWants
	field := func(name string) (string, bool) {
		v, ok := r.PostForm[name]
		if !ok || len(v) == 0 {
			return "", false
		}
		return v[0], true
	}
	if v, ok := field("necesita"); ok {
		w.Needs = issues.SplitSkills(v)
	}
	if v, ok := field("carpetas"); ok {
		w.Folders = issues.SplitList(v)
	}
	if v, ok := field("talla"); ok {
		n, err := issues.ParseSize(v)
		if err != nil {
			return w, err
		}
		w.Size = &n
	}
	if v, ok := field("nivel"); ok {
		n, err := issues.ParseLevel(v)
		if err != nil {
			return w, err
		}
		w.Level = &n
	}
	return w, nil
}

// queueCapForm lee el formulario del tope; un campo vacío es sin ese tope.
func queueCapForm(r *http.Request) (issues.QueueCap, error) {
	out := issues.QueueCap{TakeAway: r.PostFormValue("quitar") == "si", Plan: r.PostFormValue("plan") == "si"}
	number := func(name string) (int64, error) {
		v := strings.TrimSpace(r.PostFormValue(name))
		if v == "" {
			return 0, nil
		}
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 0 {
			return 0, issues.ErrQueueCap
		}
		return n, nil
	}
	tokens, err := number("tokens")
	if err != nil {
		return out, err
	}
	minutes, err := number("minutos")
	if err != nil || minutes > issues.QueueCapMaxMinutes {
		return out, issues.ErrQueueCap
	}
	out.MaxTokens, out.MaxMinutes = tokens, int(minutes)
	return out, nil
}

// capValue es un tope en su campo; vacío sin él.
func capValue(n int64) string {
	if n <= 0 {
		return ""
	}
	return strconv.FormatInt(n, 10)
}

// queueFitText es a quién pide el issue, en una línea; "" si no pide nada.
func queueFitText(i issues.QueueItem) string {
	var parts []string
	if len(i.Needs) > 0 {
		parts = append(parts, "Pide: "+strings.Join(i.Needs, ", "))
	}
	if i.Size > 0 {
		parts = append(parts, "talla "+issues.SizeLabel(i.Size))
	}
	if i.Level > 0 {
		parts = append(parts, "nivel "+issues.LevelLabel(i.Level)+" o más")
	}
	if len(i.Folders) > 0 {
		parts = append(parts, "carpetas "+strings.Join(i.Folders, ", "))
	}
	return strings.Join(parts, " · ")
}

func (s *Server) agentQueueRelease(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	i, ok := s.issueOf(w, r, ref)
	if !ok {
		return
	}
	ctx := r.Context()
	if !s.isMember(ctx, ref.Project, &u) {
		s.done(w, r, ref, "nopuedes", "")
		return
	}
	by := issues.Releaser{User: u.ID, Force: s.can(ctx, &u, authz.ProjectLand, ref), Person: u.Kind != "agent"}
	err := s.issues.Release(ctx, convProject(ref), i.Number, convActor(u), by, r.PostFormValue("motivo"))
	s.issueBack(w, r, ref, i, err, "cola-soltado", "")
}

// agentQueueErase borra lo que dejó escrito un intento. La ruta pide los ajustes del proyecto; además, solo una persona.
func (s *Server) agentQueueErase(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	i, ok := s.issueOf(w, r, ref)
	if !ok {
		return
	}
	if u.Kind == "agent" {
		s.done(w, r, ref, "nopuedes", "")
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		s.notFound(w, r)
		return
	}
	if r.PostFormValue("confirmar") != "si" {
		s.issueBack(w, r, ref, i, nil, "cola-confirma", "cola")
		return
	}
	err = s.issues.EraseAttempt(r.Context(), convProject(ref), i.Number, id, u.ID)
	if err == nil {
		s.audit.Log(r.Context(), audit.Event{OrgID: &ref.Project.OrgID, Action: audit.QueueAttemptErased, ResourceKind: "project", ResourceID: ref.Project.Slug,
			Detail: map[string]any{"issue": i.Number, "intento": id}, IP: clientIP(r)}.By(authz.ActorOf(u)))
	}
	s.issueBack(w, r, ref, i, err, "cola-borrado", "cola")
}
