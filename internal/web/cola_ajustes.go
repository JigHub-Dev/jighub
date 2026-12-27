package web

// Ajustes → Cola de agentes: cuánto dura lo que toma un agente y cuánto cabe (internal/issues). Los cambia una persona con los
// ajustes del proyecto: ni un agente ni un token. La API solo los enseña.

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/issues"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vrevision"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, _, p *http.ServeMux) {
		const b = "/{org}/{proj}/ajustes/cola"
		p.HandleFunc("GET "+b, s.project(s.queueLimitsPage))
		p.HandleFunc("POST "+b, s.project(s.writer(authz.ProjectSettings, s.queueLimitsSave)))
	})
	vbase.AuditLabels[audit.QueueSettings] = "Cambió el plazo y los topes de la cola de agentes" // idioma: no (AuditLabels es de otra zona; traducción en textos)
}

func queueLimitFields(ctx context.Context, l issues.QueueLimits) []vrevision.QueueLimitField {
	d := issues.DefaultQueueLimits()
	return []vrevision.QueueLimitField{
		{Name: "horas", Label: textos.RevisionCompararColaTopeHoras.T(ctx), Value: strconv.Itoa(l.Hours), Max: issues.QueueLeaseMaxHours, Default: d.Hours},
		{Name: "por_agente", Label: textos.RevisionCompararColaTopeAgente.T(ctx), Value: strconv.Itoa(l.PerAgent), Max: issues.QueueAgentMax, Default: d.PerAgent},
		{Name: "por_responsable", Label: textos.RevisionCompararColaTopeResponsable.T(ctx), Value: strconv.Itoa(l.PerOwner), Max: issues.QueueOwnerMax, Default: d.PerOwner},
		{Name: "en_proyecto", Label: textos.RevisionCompararColaTopeProyecto.T(ctx), Value: strconv.Itoa(l.PerProject), Max: issues.QueueMax, Default: d.PerProject},
		{Name: "en_cola", Label: textos.RevisionCompararColaTopeCola.T(ctx), Value: strconv.Itoa(l.Max), Max: issues.QueueMax, Default: d.Max},
		{Name: "intentos", Label: textos.RevisionCompararColaTopeIntentos.T(ctx), Value: strconv.Itoa(l.Tries), Max: issues.QueueTriesMax, Default: d.Tries},
	}
}

// queueLimitsVM arma la pantalla con lo guardado. ok=false: ya respondió.
func (s *Server) queueLimitsVM(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) (vrevision.QueueLimitsVM, bool) {
	base, _, ok := s.settingsBase(w, r, ref, u, "cola", textos.RevisionCompararColaDeAgentes.T(r.Context()))
	if !ok {
		return vrevision.QueueLimitsVM{}, false
	}
	vm := vrevision.QueueLimitsVM{PS: base}
	limits, err := s.issues.QueueLimits(r.Context(), convProject(ref))
	if err != nil {
		s.logErr(r, err)
		s.fail(w, r, http.StatusInternalServerError, textos.RevisionCompararColaNoLeerAjustes.T(r.Context()), textos.RevisionCompararFalloNuestro.T(r.Context()))
		return vm, false
	}
	vm.Fields, vm.WaitOnClash = queueLimitFields(r.Context(), limits), limits.WaitOnClash
	if vm.Breaker, err = s.issues.Breaker(r.Context(), convProject(ref)); err != nil {
		s.logErr(r, err)
		s.fail(w, r, http.StatusInternalServerError, textos.RevisionCompararColaNoLeerAjustes.T(r.Context()), textos.RevisionCompararFalloNuestro.T(r.Context()))
		return vm, false
	}
	return vm, true
}

func (s *Server) queueLimitsPage(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	if vm, ok := s.queueLimitsVM(w, r, ref, u); ok {
		s.render(w, r, http.StatusOK, vrevision.QueueLimitsView(vm))
	}
}

func (s *Server) queueLimitsSave(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	if !personHere(r, u) {
		s.fail(w, r, http.StatusForbidden, textos.RevisionCompararColaLoCambiaPersona.T(r.Context()), textos.RevisionCompararColaNiAgentesNiTokens.T(r.Context()))
		return
	}
	if !s.formOrFail(w, r) {
		return
	}
	// Vacío es «el de fábrica»; lo que no es un número, un cero, que no pasa el margen.
	read := func(name string, def int) int {
		raw := formVal(r, name)
		if raw == "" {
			return def
		}
		n, err := strconv.Atoi(raw)
		if err != nil {
			return 0
		}
		return n
	}
	d := issues.DefaultQueueLimits()
	in := issues.QueueLimits{Hours: read("horas", d.Hours), PerAgent: read("por_agente", d.PerAgent), PerOwner: read("por_responsable", d.PerOwner),
		PerProject: read("en_proyecto", d.PerProject), Max: read("en_cola", d.Max), Tries: read("intentos", d.Tries),
		WaitOnClash: formVal(r, "choque") == "esperar"}
	err := s.issues.SetQueueLimits(r.Context(), convProject(ref), in)
	if err == nil {
		s.audit.Log(r.Context(), audit.Event{OrgID: &ref.Project.OrgID, Action: audit.QueueSettings, ResourceKind: "project",
			ResourceID: ref.Project.ID.String(), IP: clientIP(r), Detail: map[string]any{"horas": in.Hours, "por_agente": in.PerAgent,
				"por_responsable": in.PerOwner, "en_proyecto": in.PerProject, "en_cola": in.Max, "intentos": in.Tries,
				"esperar_por_choque": in.WaitOnClash}}.By(authz.ActorOf(u)))
		s.finish(w, r, ref.Base()+"/ajustes/cola", nil, textos.RevisionCompararGuardado.T(r.Context()))
		return
	}
	vm, ok := s.queueLimitsVM(w, r, ref, &u)
	if !ok {
		return
	}
	for i, f := range vm.Fields {
		vm.Fields[i].Value = formVal(r, f.Name)
	}
	vm.WaitOnClash = in.WaitOnClash
	status := http.StatusUnprocessableEntity
	if errors.Is(err, issues.ErrQueueSettings) {
		vm.Alert = vbase.Capitalize(idioma.Mensaje(r.Context(), err)) + "."
	} else {
		status, vm.Alert = http.StatusInternalServerError, ownFault(r.Context(), textos.RevisionCompararColaNoSeGuardoAjustes.T(r.Context()), err)
	}
	s.render(w, r, status, vrevision.QueueLimitsView(vm))
}
