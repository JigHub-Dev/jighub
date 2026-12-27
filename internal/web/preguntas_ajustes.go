package web

// Ajustes → Preguntas: cuánto espera la pregunta de un agente antes de caducar y cuántas caben (internal/issues). Los cambia
// una persona con los ajustes del proyecto: ni un agente ni un token. La API solo los deja leer.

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
	"jighub/internal/web/vistas/vtrabajo"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, _, p *http.ServeMux) {
		const b = "/{org}/{proj}/ajustes/preguntas"
		p.HandleFunc("GET "+b, s.project(s.questionLimitsPage))
		p.HandleFunc("POST "+b, s.project(s.writer(authz.ProjectSettings, s.questionLimitsSave)))
	})
	issuesImportarAudit(audit.QuestionSettings, textos.IssuesIPregAudAjustes)
	issuesImportarAudit(audit.QuestionErased, textos.IssuesIPregAudBorrada)
}

func questionLimitFields(ctx context.Context, l issues.QuestionLimits) []vtrabajo.QuestionLimitField {
	d := issues.DefaultQuestionLimits()
	return []vtrabajo.QuestionLimitField{
		{Name: "horas", Label: textos.IssuesIPregAjHoras.T(ctx), Value: strconv.Itoa(l.Hours), Max: issues.QuestionMaxHours, Default: d.Hours},
		{Name: "por_agente", Label: textos.IssuesIPregAjPorAgente.T(ctx), Value: strconv.Itoa(l.PerAgent), Max: issues.QuestionMaxPerAgent, Default: d.PerAgent},
		{Name: "por_responsable", Label: textos.IssuesIPregAjPorResponsable.T(ctx), Value: strconv.Itoa(l.PerOwner), Max: issues.QuestionMaxWaiting, Default: d.PerOwner},
		{Name: "en_proyecto", Label: textos.IssuesIPregAjEnProyecto.T(ctx), Value: strconv.Itoa(l.PerProject), Max: issues.QuestionMaxWaiting, Default: d.PerProject},
		{Name: "por_dia", Label: textos.IssuesIPregAjPorDia.T(ctx), Value: strconv.Itoa(l.PerDayOwner), Max: issues.QuestionMaxPerDay, Default: d.PerDayOwner},
	}
}

// questionLimitsVM arma la pantalla con lo guardado. ok=false: ya respondió.
func (s *Server) questionLimitsVM(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) (vtrabajo.QuestionLimitsVM, bool) {
	base, _, ok := s.settingsBase(w, r, ref, u, "preguntas", textos.IssuesIPregTitulo.T(r.Context()))
	if !ok {
		return vtrabajo.QuestionLimitsVM{}, false
	}
	vm := vtrabajo.QuestionLimitsVM{PS: base}
	limits, err := s.issues.QuestionLimits(r.Context(), convProject(ref))
	if err != nil {
		s.logErr(r, err)
		s.fail(w, r, http.StatusInternalServerError, textos.IssuesIPregAjNoLeer.T(r.Context()), textos.IssuesIFalloNuestro.T(r.Context()))
		return vm, false
	}
	vm.Fields = questionLimitFields(r.Context(), limits)
	return vm, true
}

func (s *Server) questionLimitsPage(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	if vm, ok := s.questionLimitsVM(w, r, ref, u); ok {
		s.render(w, r, http.StatusOK, vtrabajo.QuestionLimitsView(vm))
	}
}

// personHere dice que quien pide es una persona con su sesión: ni una cuenta de agente ni un token.
func personHere(r *http.Request, u store.User) bool {
	a, has := ctxActor(r.Context())
	return u.Kind != "agent" && (!has || a.Token == nil)
}

func (s *Server) questionLimitsSave(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	if !personHere(r, u) {
		s.fail(w, r, http.StatusForbidden, textos.IssuesIPregAjPersona.T(r.Context()), textos.IssuesIPregAjNoAgentes.T(r.Context()))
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
	d := issues.DefaultQuestionLimits()
	in := issues.QuestionLimits{Hours: read("horas", d.Hours), PerAgent: read("por_agente", d.PerAgent),
		PerOwner: read("por_responsable", d.PerOwner), PerProject: read("en_proyecto", d.PerProject), PerDayOwner: read("por_dia", d.PerDayOwner)}
	err := s.issues.SetQuestionLimits(r.Context(), convProject(ref), in)
	if err == nil {
		s.audit.Log(r.Context(), audit.Event{OrgID: &ref.Project.OrgID, Action: audit.QuestionSettings, ResourceKind: "project",
			ResourceID: ref.Project.ID.String(), IP: clientIP(r), Detail: map[string]any{"horas": in.Hours, "por_agente": in.PerAgent,
				"por_responsable": in.PerOwner, "en_proyecto": in.PerProject, "por_dia": in.PerDayOwner}}.By(authz.ActorOf(u)))
		s.finish(w, r, ref.Base()+"/ajustes/preguntas", nil, textos.IssuesIPregAjGuardado.T(r.Context()))
		return
	}
	vm, ok := s.questionLimitsVM(w, r, ref, &u)
	if !ok {
		return
	}
	for i, f := range vm.Fields {
		vm.Fields[i].Value = formVal(r, f.Name)
	}
	status := http.StatusUnprocessableEntity
	if errors.Is(err, issues.ErrQuestionSettings) {
		vm.Alert = vbase.Capitalize(idioma.Mensaje(r.Context(), err)) + "."
	} else {
		status, vm.Alert = http.StatusInternalServerError, ownFault(r.Context(), textos.IssuesIPregAjNoGuardado.T(r.Context()), err)
	}
	s.render(w, r, status, vtrabajo.QuestionLimitsView(vm))
}
