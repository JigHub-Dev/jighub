package web

// «Troncos» de un agente: en qué troncos puede entrar cambios (internal/tokens/troncos.go). Lo ve y lo cambia quien gestiona el
// agente (loadAgent: su responsable o quien administra la organización responsable), nunca un agente.

import (
	"context"
	"log/slog"
	"net/http"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/store"
	"jighub/internal/tokens"
)

func init() {
	auditLabels[audit.AgentTrunksSet] = "Cambió en qué troncos entra un agente"
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, p *http.ServeMux) {
		for _, base := range []string{"/ajustes/agentes/{handle}", "/orgs/{org}/agentes/{handle}"} {
			g.HandleFunc("GET "+base+"/troncos", s.acct(s.agentTrunksView))
			g.HandleFunc("POST "+base+"/troncos", s.acct(s.agentTrunksSave))
		}
	})
}

// AgentTrunksVM es la página.
type AgentTrunksVM struct {
	Page
	Handle, Base  string // Base: la página del agente
	Value, Status string
	Error         string
	Set           bool
	ByJig         bool // jig entiende el permiso por tronco: el límite vale también para lo que entra con jig
}

func trunksStatus(names []string) string {
	if names == nil {
		return "Sin límite: puede entrar en cualquier tronco donde tenga permiso."
	}
	return "Solo puede entrar en: " + strings.Join(names, ", ") + "."
}

// agentTrunksSummary es la línea de la página del agente.
func (s *Server) agentTrunksSummary(ctx context.Context, agent uuid.UUID) string {
	names, err := tokens.AgentTrunks(ctx, s.q, agent)
	if err != nil {
		slog.WarnContext(ctx, "troncos de agentes: no se pudo leer", "agente", agent, "error", err)
		return "No se pudo leer en qué troncos puede entrar."
	}
	return trunksStatus(names)
}

// trunkScopeByJig: si no se sabe, la página dice lo prudente (jig no lo limita).
func (s *Server) trunkScopeByJig(ctx context.Context) bool {
	if s.jd == nil {
		return false
	}
	ok, err := s.jd.LandTrunkScope(ctx)
	return err == nil && ok
}

func (s *Server) agentTrunksVM(w http.ResponseWriter, r *http.Request, u store.User, a store.User, base string) (AgentTrunksVM, bool) {
	vm := AgentTrunksVM{Handle: a.Handle, Base: base, Page: s.pageFor(w, r, u, "Troncos de "+a.Handle, "ajustes",
		Crumb{Label: "Agentes", Href: "/ajustes/agentes"}, Crumb{Label: a.Handle, Href: base}, Crumb{Label: "Troncos"})}
	names, err := tokens.AgentTrunks(r.Context(), s.q, a.ID)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer los troncos del agente", err.Error())
		return vm, false
	}
	vm.Status, vm.Set, vm.Value = trunksStatus(names), names != nil, strings.Join(names, "\n")
	vm.ByJig = s.trunkScopeByJig(r.Context())
	return vm, true
}

func (s *Server) agentTrunksView(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	a, base, ok := s.loadAgent(w, r, c)
	if !ok {
		return
	}
	vm, ok := s.agentTrunksVM(w, r, u, a, base)
	if !ok {
		return
	}
	s.render(w, r, http.StatusOK, agentTrunksPage(vm))
}

func (s *Server) agentTrunksSave(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if !s.formOrFail(w, r) {
		return
	}
	a, base, ok := s.loadAgent(w, r, c)
	if !ok {
		return
	}
	ctx := r.Context()
	text := formVal(r, "troncos")
	names, err := tokens.ParseAgentTrunks(text)
	if err != nil {
		vm, ok := s.agentTrunksVM(w, r, u, a, base)
		if !ok {
			return
		}
		vm.Error, vm.Value = capitalize(err.Error())+".", text
		s.render(w, r, http.StatusUnprocessableEntity, agentTrunksPage(vm))
		return
	}
	if formVal(r, "quitar") != "" || names == nil {
		s.finish(w, r, base+"/troncos", s.putAgentTrunks(ctx, c, a, nil), "Sin límite de troncos.")
		return
	}
	s.finish(w, r, base+"/troncos", s.putAgentTrunks(ctx, c, a, names), "Troncos guardados.")
}

// putAgentTrunks pone los troncos de un agente (nil: todos) y lo apunta. Quien llama ya comprobó que c lo gestiona.
func (s *Server) putAgentTrunks(ctx context.Context, c accounts.Caller, a store.User, names []string) error {
	event := audit.Event{OrgID: a.ResponsibleOrgID, Action: audit.AgentTrunksSet, ResourceKind: "agent", ResourceID: a.Handle, IP: c.IP,
		Detail: map[string]any{"troncos": "todos"}}
	var err error
	if names == nil {
		err = s.q.AgentTrunksDelete(ctx, a.ID)
	} else {
		event.Detail = map[string]any{"troncos": names}
		by := c.Actor.ID
		err = s.q.AgentTrunksPut(ctx, store.AgentTrunksPutParams{AgentID: a.ID, Trunks: names, UpdatedBy: &by})
	}
	if err == nil {
		s.audit.Log(ctx, event.By(c.Actor))
	}
	return err
}
