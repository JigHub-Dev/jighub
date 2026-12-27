package web

import (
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
)

// Cortacircuitos de la cola (docs/diseno/CORTACIRCUITOS.md): el ajuste en Ajustes, «Cola de agentes», y «Volver a habilitar»
// en la página de la cola. Las dos cosas las hace una persona con los ajustes del proyecto: ni agentes ni tokens.

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, _, p *http.ServeMux) {
		p.HandleFunc("POST /{org}/{proj}/ajustes/cola/cortacircuitos", s.project(s.writer(authz.ProjectSettings, s.breakerSave)))
		p.HandleFunc("POST /{org}/{proj}/issues/cola/habilitar", s.project(s.writer(authz.ProjectSettings, s.breakerLift)))
	})
	vbase.AuditLabels[audit.QueueBreakerSet] = textos.ProyectoVariosAudCortacircuitos.En(idioma.ES)
	vbase.AuditLabels[audit.QueueBreakerLifted] = textos.ProyectoVariosAudHabilitado.En(idioma.ES)
}

func (s *Server) breakerSave(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	if !personHere(r, u) {
		s.fail(w, r, http.StatusForbidden, textos.ProyectoVariosCortaLoPone.T(r.Context()), textos.ProyectoVariosNiAgentesNiEditan.T(r.Context()))
		return
	}
	if !s.formOrFail(w, r) {
		return
	}
	// Sin cifra de cambios está apagado; sin horas, las sugeridas. Lo que no es un número no pasa el margen.
	read := func(name string, def int) int {
		raw := formVal(r, name)
		if raw == "" {
			return def
		}
		n, err := strconv.Atoi(raw)
		if err != nil {
			return -1
		}
		return n
	}
	in := issues.Breaker{Reverts: read("revertidos", 0), Hours: read("horas", issues.BreakerSuggestedHours)}
	err := s.issues.SetBreaker(r.Context(), convProject(ref), u.ID, in)
	if errors.Is(err, issues.ErrBreakerValues) {
		s.fail(w, r, http.StatusUnprocessableEntity, textos.ProyectoVariosNoSeGuardo.T(r.Context()), vbase.Capitalize(idioma.Mensaje(r.Context(), err))+".")
		return
	}
	if err != nil {
		s.logErr(r, err)
		s.fail(w, r, http.StatusInternalServerError, textos.ProyectoVariosNoSeGuardo.T(r.Context()), textos.ProyectoVariosFalloNuestro.T(r.Context()))
		return
	}
	s.audit.Log(r.Context(), audit.Event{OrgID: &ref.Project.OrgID, Action: audit.QueueBreakerSet, ResourceKind: "project",
		ResourceID: ref.Project.ID.String(), IP: clientIP(r), Detail: map[string]any{"revertidos": in.Reverts, "horas": in.Hours}}.By(authz.ActorOf(u)))
	s.finish(w, r, ref.Base()+"/ajustes/cola", nil, textos.ProyectoVariosGuardado.T(r.Context()))
}

func (s *Server) breakerLift(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	if !personHere(r, u) {
		s.fail(w, r, http.StatusForbidden, textos.ProyectoVariosFrenadoHabilita.T(r.Context()), textos.ProyectoVariosNiAgentesNiHacen.T(r.Context()))
		return
	}
	if !s.formOrFail(w, r) {
		return
	}
	agent := formVal(r, "agente")
	changed, err := s.issues.LiftBreaker(r.Context(), convProject(ref), agent, u.ID)
	if err != nil {
		s.logErr(r, err)
		s.fail(w, r, http.StatusInternalServerError, textos.ProyectoVariosNoSeGuardo.T(r.Context()), textos.ProyectoVariosFalloNuestro.T(r.Context()))
		return
	}
	msg := textos.ProyectoVariosYaPodiaTomar.T(r.Context())
	if changed {
		s.audit.Log(r.Context(), audit.Event{OrgID: &ref.Project.OrgID, Action: audit.QueueBreakerLifted, ResourceKind: "project",
			ResourceID: ref.Project.ID.String(), IP: clientIP(r), Detail: map[string]any{"agente": agent}}.By(authz.ActorOf(u)))
		msg = textos.ProyectoVariosVuelveATomar.T(r.Context())
	}
	s.finish(w, r, ref.Base()+"/issues/cola", nil, msg)
}
