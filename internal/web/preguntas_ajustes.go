package web

// Ajustes → Preguntas: cuánto espera la pregunta de un agente antes de caducar y cuántas caben (internal/issues). Los cambia
// una persona con los ajustes del proyecto: ni un agente ni un token. La API solo los deja leer.

import (
	"errors"
	"net/http"
	"strconv"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/issues"
	"jighub/internal/store"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, _, p *http.ServeMux) {
		const b = "/{org}/{proj}/ajustes/preguntas"
		p.HandleFunc("GET "+b, s.project(s.questionLimitsPage))
		p.HandleFunc("POST "+b, s.project(s.writer(authz.ProjectSettings, s.questionLimitsSave)))
	})
	auditLabels[audit.QuestionSettings] = "Cambió el plazo y los topes de las preguntas de los agentes"
	auditLabels[audit.QuestionErased] = "Borró para siempre una pregunta de un agente"
}

// QuestionLimitsVM es la pantalla.
type QuestionLimitsVM struct {
	PS     ProjectSettingsVM
	Fields []QuestionLimitField
	Alert  string
}

// QuestionLimitField es una de las cifras: lo guardado (o lo escrito), su margen y la de fábrica.
type QuestionLimitField struct {
	Name, Label, Value string
	Max, Default       int
}

func questionLimitFields(l issues.QuestionLimits) []QuestionLimitField {
	d := issues.DefaultQuestionLimits()
	return []QuestionLimitField{
		{Name: "horas", Label: "Horas que espera una pregunta antes de caducar", Value: strconv.Itoa(l.Hours), Max: issues.QuestionMaxHours, Default: d.Hours},
		{Name: "por_agente", Label: "Esperando a la vez, de un agente", Value: strconv.Itoa(l.PerAgent), Max: issues.QuestionMaxPerAgent, Default: d.PerAgent},
		{Name: "por_responsable", Label: "Esperando a la vez, de los agentes de un mismo responsable", Value: strconv.Itoa(l.PerOwner), Max: issues.QuestionMaxWaiting, Default: d.PerOwner},
		{Name: "en_proyecto", Label: "Esperando a la vez en el proyecto", Value: strconv.Itoa(l.PerProject), Max: issues.QuestionMaxWaiting, Default: d.PerProject},
		{Name: "por_dia", Label: "En 24 horas, de los agentes de un mismo responsable", Value: strconv.Itoa(l.PerDayOwner), Max: issues.QuestionMaxPerDay, Default: d.PerDayOwner},
	}
}

// questionLimitsVM arma la pantalla con lo guardado. ok=false: ya respondió.
func (s *Server) questionLimitsVM(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) (QuestionLimitsVM, bool) {
	base, _, ok := s.settingsBase(w, r, ref, u, "preguntas", "Preguntas")
	if !ok {
		return QuestionLimitsVM{}, false
	}
	vm := QuestionLimitsVM{PS: base}
	limits, err := s.issues.QuestionLimits(r.Context(), convProject(ref))
	if err != nil {
		s.logErr(r, err)
		s.fail(w, r, http.StatusInternalServerError, "No se pudieron leer los ajustes", "Es un fallo nuestro; inténtalo de nuevo.")
		return vm, false
	}
	vm.Fields = questionLimitFields(limits)
	return vm, true
}

func (s *Server) questionLimitsPage(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	if vm, ok := s.questionLimitsVM(w, r, ref, u); ok {
		s.render(w, r, http.StatusOK, questionLimitsView(vm))
	}
}

// personHere dice que quien pide es una persona con su sesión: ni una cuenta de agente ni un token.
func personHere(r *http.Request, u store.User) bool {
	a, has := ctxActor(r.Context())
	return u.Kind != "agent" && (!has || a.Token == nil)
}

func (s *Server) questionLimitsSave(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	if !personHere(r, u) {
		s.fail(w, r, http.StatusForbidden, "El plazo y los topes los cambia una persona", "Ni los agentes ni los tokens los editan.")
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
		s.finish(w, r, ref.Base()+"/ajustes/preguntas", nil, "Guardado.")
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
		vm.Alert = capitalize(err.Error()) + "."
	} else {
		status, vm.Alert = http.StatusInternalServerError, ownFault(r.Context(), "No se guardó. Prueba otra vez en un momento.", err)
	}
	s.render(w, r, status, questionLimitsView(vm))
}
