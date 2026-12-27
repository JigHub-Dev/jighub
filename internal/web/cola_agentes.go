package web

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/issues"
	"jighub/internal/porque"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vrevision"
)

// La cola de trabajo para agentes en la web (docs/diseno/COLA-DE-AGENTES.md): la ven los miembros; pone y saca quien gestiona
// issues (project.land) y es una persona, que además las ordena; suelta esa misma gente o quien responde por el agente que lo tiene.

func init() {
	vbase.AuditLabels[audit.QueueAttemptErased] = "Borró el texto de un intento de la cola de agentes" // idioma: no (AuditLabels es de otra zona; traducción en textos)
	vbase.AuditLabels[audit.QueuePaused] = "Pausó el reparto de la cola de agentes"                    // idioma: no (AuditLabels es de otra zona; traducción en textos)
	vbase.AuditLabels[audit.QueueResumed] = "Reanudó el reparto de la cola de agentes"                 // idioma: no (AuditLabels es de otra zona; traducción en textos)
	vbase.AuditLabels[audit.PlanPaused] = "Pausó un plan de la cola de agentes"                        // idioma: no (AuditLabels es de otra zona; traducción en textos)
	vbase.AuditLabels[audit.PlanResumed] = "Reanudó un plan de la cola de agentes"                     // idioma: no (AuditLabels es de otra zona; traducción en textos)
}

// SweepQueue devuelve a la cola lo que pasó su plazo; lo llama la pasada de fondo (jobs.WithQueueSweep).
func (s *Server) SweepQueue(ctx context.Context) error { return s.issues.SweepQueue(ctx) }

// whyNobody es por qué nadie toma cada tarea libre de items, como lo puede saber u (internal/porque). u es miembro.
func (s *Server) whyNobody(ctx context.Context, ref vbase.ProjectRef, u *store.User, items []issues.QueueItem) (map[int][]string, error) {
	viewer, token := ctxActor(ctx)
	if !token {
		viewer = actorOf(u)
	}
	return porque.Sources{Issues: s.issues, Q: s.q, Authz: s.authz, Limits: s.agentLimits, ForViewer: true}.Explain(ctx, viewer, ref.Project, convProject(ref), items)
}

// issueQueueWhy pone en q por qué nadie toma el issue n, que está libre en la cola.
// issueQueueWhy la llama la ficha, que ya devolvió a la cola lo caducado.
func (s *Server) issueQueueWhy(ctx context.Context, ref vbase.ProjectRef, u *store.User, n int, q *vbase.IssueQueueState) error {
	items, err := s.issues.QueueNow(ctx, convProject(ref))
	if err != nil {
		return err
	}
	k := slices.IndexFunc(items, func(i issues.QueueItem) bool { return i.Number == n })
	if k < 0 {
		return nil
	}
	if it := items[k]; !it.Exhausted() || it.Changed { // que está agotado ya lo dice la ficha
		q.Waiting = it.WaitingIn(ctx)
	}
	why, err := s.whyNobody(ctx, ref, u, items[k:k+1])
	q.Why = why[n]
	return err
}

func (s *Server) agentQueuePage(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	ctx := r.Context()
	if !s.isMember(ctx, ref.Project, u) {
		s.notFound(w, r)
		return
	}
	pg, err := s.issuePage0(ctx, ref, u, textos.RevisionCompararColaDeAgentes.T(ctx), vbase.Crumb{Label: textos.RevisionCompararColaDeAgentes.T(ctx)})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	if kind, text := s.takeFlash(w, r); text != "" {
		pg.Flash, pg.FlashKind = text, kind
	}
	items, err := s.issues.Queue(ctx, convProject(ref))
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.RevisionCompararColaNoLeimos.T(ctx), err.Error())
		return
	}
	limits, err := s.issues.QueueLimits(ctx, convProject(ref))
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.RevisionCompararColaNoLeimos.T(ctx), err.Error())
		return
	}
	open := !ref.Project.ArchivedAt.Valid
	vm := vrevision.AgentQueueVM{Page: pg, Base: ref.Base() + "/issues", Items: items, Triage: open && s.can(ctx, u, authz.ProjectLand, ref), Me: u.ID,
		Hours: limits.Hours, Pause: limits.Pause, CanLimits: open && u.Kind != "agent" && s.can(ctx, u, authz.ProjectSettings, ref)}
	// Sin los motivos la página sigue sirviendo.
	if vm.Why, err = s.whyNobody(ctx, ref, u, items); err != nil {
		s.logErr(r, err)
	}
	if vm.Stopped, err = s.issues.BreakerStops(ctx, convProject(ref)); err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.RevisionCompararColaNoLeimos.T(ctx), err.Error())
		return
	}
	if vm.Triage {
		for _, i := range items {
			if !i.Exhausted() || i.Changed || len(vm.Exhausted) >= exhaustedShown {
				continue
			}
			history, err := s.issues.Attempts(ctx, convProject(ref), i.Number)
			if err != nil {
				s.fail(w, r, http.StatusInternalServerError, textos.RevisionCompararColaNoLeimos.T(ctx), err.Error())
				return
			}
			vm.Exhausted = append(vm.Exhausted, vrevision.ExhaustedRow{Item: i, History: history})
		}
	}
	s.render(w, r, http.StatusOK, vrevision.IssueQueueView(vm))
}

// exhaustedShown son los agotados que la página enseña con su historia; al devolver unos salen los siguientes.
const exhaustedShown = 30

// agentQueueSet pone, cambia la prioridad, ordena o saca.
func (s *Server) agentQueueSet(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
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
func (s *Server) agentQueuePause(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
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
			s.fail(w, r, http.StatusUnprocessableEntity, textos.RevisionCompararColaNoSePauso.T(ctx), vbase.Capitalize(idioma.Mensaje(ctx, err))+".")
			return
		}
		s.logErr(r, err)
		s.fail(w, r, http.StatusInternalServerError, textos.RevisionCompararNoSeGuardo.T(ctx), textos.RevisionCompararFalloNuestro.T(ctx))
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
func (s *Server) agentQueueRetry(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	if u.Kind == "agent" {
		s.done(w, r, ref, "nopuedes", "")
		return
	}
	if err := r.ParseForm(); err != nil {
		s.fail(w, r, http.StatusBadRequest, textos.RevisionCompararColaNoSeDevolvio.T(r.Context()), textos.RevisionCompararNoLeimosFormulario.T(r.Context()))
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
		s.fail(w, r, http.StatusInternalServerError, textos.RevisionCompararNoSeGuardo.T(r.Context()), textos.RevisionCompararFalloNuestro.T(r.Context()))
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

func (s *Server) agentQueueRelease(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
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
func (s *Server) agentQueueErase(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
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
