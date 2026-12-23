package web

// Pasar la responsabilidad de un agente a otra persona (internal/accounts/agentes_traspaso.go). Se pide desde la página del
// agente y se contesta en Ajustes, Agentes. No hay ruta de API ni orden de jh: las dos partes son personas en la web.

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/notify"
	"jighub/internal/store"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vrevision"
)

func init() {
	for k, v := range map[string]string{
		audit.AgentTransferRequested: "Pidió a otra persona que responda por un agente",
		audit.AgentTransferCancelled: "Anuló la petición de traspaso de un agente",
		audit.AgentTransferRejected:  "Rechazó responder por un agente",
		audit.AgentTransferred:       "Pasó a responder por un agente",
	} {
		vbase.AuditLabels[k] = v
	}
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) {
		g.HandleFunc("POST /ajustes/agentes/{handle}/traspaso", s.acct(s.agentTransferAsk))
		g.HandleFunc("POST "+vrevision.IncomingAgentsPath+"/{id}/aceptar", s.acct(s.fresh(s.agentTransferAccept)))
		g.HandleFunc("POST "+vrevision.IncomingAgentsPath+"/{id}/rechazar", s.acct(s.agentTransferReject))
	})
}

// agentTransferAsk pide el traspaso o anula la petición pendiente.
func (s *Server) agentTransferAsk(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	a, base, ok := s.loadAgent(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	if formVal(r, "estado") == "anular" {
		s.finish(w, r, base, s.accounts.CancelAgentTransfer(r.Context(), c, a), "Petición anulada.")
		return
	}
	// Aceptada, no se deshace desde aquí: se pide confirmar quién es antes de mandarla.
	if !s.requireConfirmed(w, r, u) {
		return
	}
	_, to, err := s.accounts.RequestAgentTransfer(r.Context(), c, a, formVal(r, "persona"))
	if err != nil {
		s.finish(w, r, base, err, "")
		return
	}
	// El aviso es uno por persona y agente, con los topes de los avisos de acceso: repetir la petición no vuelve a escribirle.
	s.evAccess(r.Context(), u, to.Handle, u.ID, "agente:"+a.ID.String(), notify.Event{Title: "Te piden responder por un agente",
		Href: "/ajustes/agentes", Body: "@" + u.Handle + " quiere que respondas por un agente suyo. Se acepta o se rechaza en Ajustes, Agentes."})
	s.finish(w, r, base, nil, "Petición enviada: no cambia nada hasta que @"+to.Handle+" la acepte.")
}

func (s *Server) agentTransferAccept(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	a, previous, err := s.accounts.AcceptAgentTransfer(r.Context(), c, id)
	if err != nil {
		s.finish(w, r, "/ajustes/agentes", err, "")
		return
	}
	s.evAccess(r.Context(), u, previous.Handle, u.ID, "agente-aceptado:"+id.String(), notify.Event{Title: "Aceptaron responder por tu agente",
		Href: "/ajustes/agentes", Body: "@" + u.Handle + " responde desde ahora por el agente que le pasaste."})
	s.finish(w, r, "/ajustes/agentes/"+a.Handle, nil, "Desde ahora respondes por @"+a.Handle+". Sus credenciales anteriores se revocaron: crea un token nuevo.")
}

func (s *Server) agentTransferReject(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	s.finish(w, r, "/ajustes/agentes", s.accounts.RejectAgentTransfer(r.Context(), c, id), "Petición rechazada.")
}

// agentTransferState llena lo que la página del agente dice del traspaso.
func (s *Server) agentTransferState(ctx context.Context, u store.User, vm *vbase.AgentVM) {
	a := vm.Agent
	if a.DisabledAt.Valid || a.ResponsibleUserID == nil || *a.ResponsibleUserID != u.ID {
		return
	}
	vm.Transferable = true
	p, err := s.q.GetPendingAgentTransfer(ctx, a.ID)
	if err != nil {
		if !errors.Is(err, pgx.ErrNoRows) {
			slog.Warn("cuentas: no se pudo leer el traspaso pendiente", "agente", a.Handle, "error", err)
		}
		return
	}
	vm.TransferTo, vm.TransferUntil = p.ToHandle, p.ExpiresAt.Time
}

func (s *Server) incomingAgents(r *http.Request, u store.User) []store.ListAgentTransfersToRow {
	rows, err := s.q.ListAgentTransfersTo(r.Context(), u.ID)
	if err != nil {
		slog.Warn("cuentas: no se pudieron leer los traspasos de agentes", "error", err)
	}
	return rows
}
