package web

import (
	"errors"
	"net/http"
	"strconv"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/issues"
	"jighub/internal/store"
	"jighub/internal/web/vistas/vbase"
)

// Cortacircuitos de la cola (docs/diseno/CORTACIRCUITOS.md): el ajuste en Ajustes, «Cola de agentes», y «Volver a habilitar»
// en la página de la cola. Las dos cosas las hace una persona con los ajustes del proyecto: ni agentes ni tokens.

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, _, p *http.ServeMux) {
		p.HandleFunc("POST /{org}/{proj}/ajustes/cola/cortacircuitos", s.project(s.writer(authz.ProjectSettings, s.breakerSave)))
		p.HandleFunc("POST /{org}/{proj}/issues/cola/habilitar", s.project(s.writer(authz.ProjectSettings, s.breakerLift)))
	})
	vbase.AuditLabels[audit.QueueBreakerSet] = "Cambió el cortacircuitos de la cola de agentes"
	vbase.AuditLabels[audit.QueueBreakerLifted] = "Volvió a habilitar en la cola a un agente frenado por reversiones"
}

func (s *Server) breakerSave(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	if !personHere(r, u) {
		s.fail(w, r, http.StatusForbidden, "El cortacircuitos lo pone una persona", "Ni los agentes ni los tokens lo editan.")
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
		s.fail(w, r, http.StatusUnprocessableEntity, "No se guardó", vbase.Capitalize(err.Error())+".")
		return
	}
	if err != nil {
		s.logErr(r, err)
		s.fail(w, r, http.StatusInternalServerError, "No se guardó", "Es un fallo nuestro; inténtalo de nuevo.")
		return
	}
	s.audit.Log(r.Context(), audit.Event{OrgID: &ref.Project.OrgID, Action: audit.QueueBreakerSet, ResourceKind: "project",
		ResourceID: ref.Project.ID.String(), IP: clientIP(r), Detail: map[string]any{"revertidos": in.Reverts, "horas": in.Hours}}.By(authz.ActorOf(u)))
	s.finish(w, r, ref.Base()+"/ajustes/cola", nil, "Guardado.")
}

func (s *Server) breakerLift(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	if !personHere(r, u) {
		s.fail(w, r, http.StatusForbidden, "A un agente frenado lo habilita una persona", "Ni los agentes ni los tokens lo hacen.")
		return
	}
	if !s.formOrFail(w, r) {
		return
	}
	agent := formVal(r, "agente")
	changed, err := s.issues.LiftBreaker(r.Context(), convProject(ref), agent, u.ID)
	if err != nil {
		s.logErr(r, err)
		s.fail(w, r, http.StatusInternalServerError, "No se guardó", "Es un fallo nuestro; inténtalo de nuevo.")
		return
	}
	msg := "Ese agente ya podía tomar tareas."
	if changed {
		s.audit.Log(r.Context(), audit.Event{OrgID: &ref.Project.OrgID, Action: audit.QueueBreakerLifted, ResourceKind: "project",
			ResourceID: ref.Project.ID.String(), IP: clientIP(r), Detail: map[string]any{"agente": agent}}.By(authz.ActorOf(u)))
		msg = "Vuelve a tomar tareas de la cola. Lo revertido hasta ahora ya no cuenta."
	}
	s.finish(w, r, ref.Base()+"/issues/cola", nil, msg)
}
