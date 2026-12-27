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
	"jighub/internal/idioma"
	"jighub/internal/notify"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vrevision"
)

func init() {
	for k, v := range map[string]string{
		audit.AgentTransferRequested: "Pidió a otra persona que responda por un agente", // idioma: no (etiqueta de auditoría, en vbase)
		audit.AgentTransferCancelled: "Anuló la petición de traspaso de un agente",      // idioma: no (etiqueta de auditoría, en vbase)
		audit.AgentTransferRejected:  "Rechazó responder por un agente",                 // idioma: no (etiqueta de auditoría, en vbase)
		audit.AgentTransferred:       "Pasó a responder por un agente",                  // idioma: no (etiqueta de auditoría, en vbase)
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
		s.finish(w, r, base, s.accounts.CancelAgentTransfer(r.Context(), c, a), textos.RevisionAgentesTraspasoAnulada.T(r.Context()))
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
	theirs := idioma.Con(r.Context(), to.Language)
	s.evAccess(r.Context(), u, to.Handle, u.ID, "agente:"+a.ID.String(), notify.Event{Title: textos.RevisionAgentesTraspasoAvisoPiden.T(theirs),
		Href: "/ajustes/agentes", Body: textos.RevisionAgentesTraspasoAvisoPidenCuerpo.T(theirs, "@"+u.Handle)})
	s.finish(w, r, base, nil, textos.RevisionAgentesTraspasoEnviada.T(r.Context(), "@"+to.Handle))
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
	theirs := idioma.Con(r.Context(), previous.Language)
	s.evAccess(r.Context(), u, previous.Handle, u.ID, "agente-aceptado:"+id.String(), notify.Event{Title: textos.RevisionAgentesTraspasoAvisoAceptaron.T(theirs),
		Href: "/ajustes/agentes", Body: textos.RevisionAgentesTraspasoAvisoAceptaronCuerpo.T(theirs, "@"+u.Handle)})
	s.finish(w, r, "/ajustes/agentes/"+a.Handle, nil, textos.RevisionAgentesTraspasoAhoraRespondes.T(r.Context(), "@"+a.Handle))
}

func (s *Server) agentTransferReject(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	s.finish(w, r, "/ajustes/agentes", s.accounts.RejectAgentTransfer(r.Context(), c, id), textos.RevisionAgentesTraspasoRechazada.T(r.Context()))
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
