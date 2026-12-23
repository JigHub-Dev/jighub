package web

// Ajustes → Cola de agentes: cuánto dura lo que toma un agente y cuánto cabe (internal/issues). Los cambia una persona con los
// ajustes del proyecto: ni un agente ni un token. La API solo los enseña.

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
		const b = "/{org}/{proj}/ajustes/cola"
		p.HandleFunc("GET "+b, s.project(s.queueLimitsPage))
		p.HandleFunc("POST "+b, s.project(s.writer(authz.ProjectSettings, s.queueLimitsSave)))
	})
	auditLabels[audit.QueueSettings] = "Cambió el plazo y los topes de la cola de agentes"
}

// QueueLimitsVM es la pantalla.
type QueueLimitsVM struct {
	PS     ProjectSettingsVM
	Fields []QueueLimitField
	Alert  string
	// WaitOnClash: con solo tareas que comparten carpetas con alguien, esperar en vez de repartirlas avisando.
	WaitOnClash bool
	// Breaker es el cortacircuitos guardado; apagado, sus dos cifras van a cero.
	Breaker issues.Breaker
}

// QueueLimitField es una de las cifras: lo guardado (o lo escrito), su margen y la de fábrica.
type QueueLimitField struct {
	Name, Label, Value string
	Max, Default       int
}

func queueLimitFields(l issues.QueueLimits) []QueueLimitField {
	d := issues.DefaultQueueLimits()
	return []QueueLimitField{
		{Name: "horas", Label: "Horas que dura lo que toma un agente, si no lo renueva", Value: strconv.Itoa(l.Hours), Max: issues.QueueLeaseMaxHours, Default: d.Hours},
		{Name: "por_agente", Label: "Tomados a la vez, por un agente", Value: strconv.Itoa(l.PerAgent), Max: issues.QueueAgentMax, Default: d.PerAgent},
		{Name: "por_responsable", Label: "Tomados a la vez, por los agentes de un mismo responsable", Value: strconv.Itoa(l.PerOwner), Max: issues.QueueOwnerMax, Default: d.PerOwner},
		{Name: "en_proyecto", Label: "Tomados a la vez en el proyecto", Value: strconv.Itoa(l.PerProject), Max: issues.QueueMax, Default: d.PerProject},
		{Name: "en_cola", Label: "Issues que caben en la cola", Value: strconv.Itoa(l.Max), Max: issues.QueueMax, Default: d.Max},
		{Name: "intentos", Label: "Intentos sin éxito antes de esperar a una persona", Value: strconv.Itoa(l.Tries), Max: issues.QueueTriesMax, Default: d.Tries},
	}
}

// queueLimitsVM arma la pantalla con lo guardado. ok=false: ya respondió.
func (s *Server) queueLimitsVM(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) (QueueLimitsVM, bool) {
	base, _, ok := s.settingsBase(w, r, ref, u, "cola", "Cola de agentes")
	if !ok {
		return QueueLimitsVM{}, false
	}
	vm := QueueLimitsVM{PS: base}
	limits, err := s.issues.QueueLimits(r.Context(), convProject(ref))
	if err != nil {
		s.logErr(r, err)
		s.fail(w, r, http.StatusInternalServerError, "No se pudieron leer los ajustes", "Es un fallo nuestro; inténtalo de nuevo.")
		return vm, false
	}
	vm.Fields, vm.WaitOnClash = queueLimitFields(limits), limits.WaitOnClash
	if vm.Breaker, err = s.issues.Breaker(r.Context(), convProject(ref)); err != nil {
		s.logErr(r, err)
		s.fail(w, r, http.StatusInternalServerError, "No se pudieron leer los ajustes", "Es un fallo nuestro; inténtalo de nuevo.")
		return vm, false
	}
	return vm, true
}

func (s *Server) queueLimitsPage(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	if vm, ok := s.queueLimitsVM(w, r, ref, u); ok {
		s.render(w, r, http.StatusOK, queueLimitsView(vm))
	}
}

func (s *Server) queueLimitsSave(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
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
		s.finish(w, r, ref.Base()+"/ajustes/cola", nil, "Guardado.")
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
		vm.Alert = capitalize(err.Error()) + "."
	} else {
		status, vm.Alert = http.StatusInternalServerError, ownFault(r.Context(), "No se guardó. Prueba otra vez en un momento.", err)
	}
	s.render(w, r, status, queueLimitsView(vm))
}
