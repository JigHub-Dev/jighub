package web

// El incidente del tronco a la cola de agentes (internal/issues/incidente.go): quien puede ordenarla lo manda desde la página
// del incidente, o enciende que vayan solos. Cada lectura del verificador manda el abierto, si toca, y cierra los de los que
// ya volvieron a verde.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/google/uuid"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/web/vistas/vbase"
)

// mayCommandQueue: una persona que hoy puede ordenar la cola del proyecto y no está bloqueada.
func (s *Server) mayCommandQueue(ctx context.Context, p store.Project, u store.User) bool {
	actor := authz.ActorOf(u)
	if !actor.IsHuman() || !s.authz.Can(ctx, actor, authz.ProjectLand, authz.ProjectRes(p)) {
		return false
	}
	blocked, err := s.com.BlockedInProject(ctx, p.ID, u)
	return err == nil && !blocked && s.com.CheckOrgBlock(ctx, p, u) == nil
}

// onTrunkVerify lo llama el vigilante con cada lectura del verificador de un tronco de versión: sus incidentes van a la cola y
// salen de ella como los de principal.
func (s *Server) onTrunkVerify(ctx context.Context, p store.Project, trunk string, v jigd.VerifyFull) error {
	org, err := s.q.GetOrg(ctx, p.OrgID)
	if err != nil {
		return fmt.Errorf("incidente a la cola: organización del proyecto: %w", err)
	}
	return s.incidentQueue(jigd.WithTrunk(ctx, trunk), p, conv.Project{ID: p.ID, OrgID: p.OrgID, OrgSlug: org.Slug, Slug: p.Slug}, v)
}

// onTrunkClosed lo llama el vigilante con cada tronco de versión cerrado: sus incidentes ya no tienen quien los ponga en verde.
func (s *Server) onTrunkClosed(ctx context.Context, p store.Project, trunk string) error {
	org, err := s.q.GetOrg(ctx, p.OrgID)
	if err != nil {
		return err
	}
	return s.issues.CloseIncidentsOfClosedTrunk(ctx, conv.Project{ID: p.ID, OrgID: p.OrgID, OrgSlug: org.Slug, Slug: p.Slug}, trunk)
}

// incidentQueue es lo que hace cada lectura del verificador con los incidentes y la cola. El tronco es el de ctx. Con un error, el
// vigilante repite la lectura.
func (s *Server) incidentQueue(ctx context.Context, p store.Project, cp conv.Project, v jigd.VerifyFull) (failed error) {
	warn := func(msg string, err error) {
		failed = errors.Join(failed, fmt.Errorf("incidente a la cola: %s: %w", msg, err))
	}
	if err := s.issues.CloseGreenIncidents(ctx, cp, v); err != nil {
		warn("no se pudo cerrar lo que volvió a verde", err)
	}
	if v.Incident == nil {
		return failed
	}
	by, err := s.issues.IncidentAuto(ctx, cp)
	if err != nil {
		warn("no se pudo leer el ajuste", err)
		return failed
	}
	if by == uuid.Nil {
		return failed
	}
	if n, err := s.issues.IncidentIssue(ctx, cp, v.Incident.ID); err != nil || n != 0 {
		if err != nil {
			warn("no se pudo leer si ya se mandó", err)
		}
		return failed
	}
	u, err := s.q.GetUser(ctx, by)
	if err != nil {
		warn("no se pudo leer quién lo encendió", err)
		return failed
	}
	// A nombre de quien lo encendió y solo mientras siga pudiendo ordenar la cola.
	if !s.mayCommandQueue(ctx, p, u) {
		return failed
	}
	trunk := jigd.TrunkOf(ctx)
	n, created, err := s.issues.QueueIncident(jigd.WithTrunk(ctx, ""), cp, conv.User(u.ID, u.Handle), issues.IncidentTaskOf(cp, *v.Incident).OnTrunk(trunk))
	switch {
	case errors.Is(err, issues.ErrSectionOff):
		// Se reintenta en la próxima lectura, mientras el incidente siga abierto.
		slog.DebugContext(ctx, "incidente a la cola: ahora no cabe", "proyecto", p.Slug, "error", err)
	case err != nil:
		warn("no se pudo mandar", err)
	case created:
		detail := map[string]any{"proyecto": p.Slug, "incidente": v.Incident.ID, "issue": n, "solo": true}
		if trunk != "" {
			detail["tronco"] = trunk
		}
		s.audit.Log(ctx, audit.Event{OrgID: &p.OrgID, Action: "incident.queue", ResourceKind: "incident", ResourceID: p.Slug + "/" + strconv.FormatInt(v.Incident.ID, 10),
			Detail: detail}.By(authz.ActorOf(u)))
	}
	return failed
}

// queueIncident manda el incidente abierto a la cola con prioridad alta.
func (s *Server) queueIncident(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	ctx := r.Context()
	p := ref.Project
	if u == nil || !s.mayCommandQueue(ctx, p, *u) {
		s.fail(w, r, http.StatusForbidden, "No puedes mandar este incidente a la cola", "A la cola la llena una persona que pueda ordenarla (permiso de entrar cambios).")
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		s.notFound(w, r)
		return
	}
	cp := convProject(ref)
	n, err := s.issues.IncidentIssue(ctx, cp, id)
	if err != nil {
		s.logErr(r, err)
		s.fail(w, r, http.StatusInternalServerError, "No pudimos mandarlo a la cola", "No se creó nada. Vuelve a intentarlo.")
		return
	}
	created := false
	if n == 0 {
		v, err := s.verifyFor(ctx, p)
		if err != nil {
			s.jigdFail(w, r, err)
			return
		}
		if v.Incident == nil || v.Incident.ID != id {
			s.fail(w, r, http.StatusConflict, "Ese incidente no está abierto", "A la cola solo se manda el que tiene el tronco en rojo.")
			return
		}
		n, created, err = s.issues.QueueIncident(ctx, cp, convActor(*u), issues.IncidentTaskOf(cp, *v.Incident))
		switch {
		case errors.Is(err, issues.ErrQueueFull):
			s.fail(w, r, http.StatusConflict, "La cola está llena", "Saca algo de la cola y vuelve a mandarlo.")
			return
		case errors.Is(err, issues.ErrSectionOff):
			s.fail(w, r, http.StatusConflict, "Los issues están apagados", "La cola reparte issues: enciéndelos en los ajustes del proyecto.")
			return
		case err != nil:
			s.logErr(r, err)
			s.fail(w, r, http.StatusInternalServerError, "No pudimos mandarlo a la cola", "No se creó nada. Vuelve a intentarlo.")
			return
		}
	}
	if created {
		s.audit.Log(ctx, audit.Event{OrgID: &p.OrgID, Action: "incident.queue", ResourceKind: "incident", ResourceID: p.Slug + "/" + strconv.FormatInt(id, 10), IP: clientIP(r),
			Detail: map[string]any{"proyecto": p.Slug, "incidente": id, "issue": n}}.By(authz.ActorOf(*u)))
		s.avisoSet(w, "ok", "En la cola como #"+strconv.Itoa(n)+", con prioridad alta. Se cierra solo cuando el tronco vuelva a verde.")
	} else {
		s.avisoSet(w, "ok", "Ya se había mandado: es el #"+strconv.Itoa(n)+".")
	}
	http.Redirect(w, r, incidentHref(ref, id), http.StatusSeeOther)
}

// incidentAutoSave enciende o apaga que los incidentes vayan solos a la cola.
func (s *Server) incidentAutoSave(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	ctx := r.Context()
	p := ref.Project
	if u == nil || !s.mayCommandQueue(ctx, p, *u) || !s.authz.Can(ctx, actorOf(u), authz.ProjectSettings, authz.ProjectRes(p)) {
		s.fail(w, r, http.StatusForbidden, "No puedes cambiar este ajuste", "Lo cambia una persona que gestione el proyecto y pueda ordenar la cola.")
		return
	}
	on := r.PostFormValue("on") == "1"
	if err := s.issues.SetIncidentAuto(ctx, convProject(ref), u.ID, on); err != nil {
		s.logErr(r, err)
		s.fail(w, r, http.StatusInternalServerError, "No pudimos guardar el ajuste", "Vuelve a intentarlo.")
		return
	}
	s.audit.Log(ctx, audit.Event{OrgID: &p.OrgID, Action: "incident.queue_auto", ResourceKind: "project", ResourceID: p.ID.String(), IP: clientIP(r),
		Detail: map[string]any{"proyecto": p.Slug, "encendido": on}}.By(authz.ActorOf(*u)))
	msg := "Apagado: los incidentes ya no van solos a la cola."
	if on {
		msg = "Encendido: cada incidente que se abra entra en la cola a tu nombre, con prioridad alta."
	}
	s.avisoSet(w, "ok", msg)
	http.Redirect(w, r, ref.Base()+"/incidentes", http.StatusSeeOther)
}

// keepClosingNote deja la nota de cierre en las notas para agentes, si quien la escribe puede escribirlas (miembro; que puede
// entrar cambios ya se comprobó). No poder guardarla no hace fallar la del incidente.
func (s *Server) keepClosingNote(ctx context.Context, cp conv.Project, p store.Project, u store.User, id int64, body string) bool {
	if !s.isMember(ctx, p, &u) {
		return false
	}
	kept, err := s.issues.KeepIncidentClosingNote(ctx, cp, issues.SwarmWriter{User: u.ID, Name: u.Handle, Owner: u.ID}, id, body)
	if err != nil {
		slog.WarnContext(ctx, "incidente: la nota de cierre no pasó a las notas del proyecto", "proyecto", p.Slug, "error", err)
	}
	return kept
}
