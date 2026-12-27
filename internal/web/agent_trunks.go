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
	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/tokens"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vrevision"
)

func init() {
	vbase.AuditLabels[audit.AgentTrunksSet] = "Cambió en qué troncos entra un agente" // idioma: no (etiqueta de auditoría, en vbase)
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, p *http.ServeMux) {
		for _, base := range []string{"/ajustes/agentes/{handle}", "/orgs/{org}/agentes/{handle}"} {
			g.HandleFunc("GET "+base+"/troncos", s.acct(s.agentTrunksView))
			g.HandleFunc("POST "+base+"/troncos", s.acct(s.agentTrunksSave))
		}
	})
}

func trunksStatus(ctx context.Context, names []string) string {
	if names == nil {
		return textos.RevisionAgentesTroncosSinLimite.T(ctx)
	}
	return textos.RevisionAgentesTroncosSolo.T(ctx, strings.Join(names, ", "))
}

// agentTrunksSummary es la línea de la página del agente.
func (s *Server) agentTrunksSummary(ctx context.Context, agent uuid.UUID) string {
	names, err := tokens.AgentTrunks(ctx, s.q, agent)
	if err != nil {
		slog.WarnContext(ctx, "troncos de agentes: no se pudo leer", "agente", agent, "error", err)
		return textos.RevisionAgentesTroncosNoSeLeyo.T(ctx)
	}
	return trunksStatus(ctx, names)
}

// trunkScopeByJig: si no se sabe, la página dice lo prudente (jig no lo limita).
func (s *Server) trunkScopeByJig(ctx context.Context) bool {
	if s.jd == nil {
		return false
	}
	ok, err := s.jd.LandTrunkScope(ctx)
	return err == nil && ok
}

func (s *Server) agentTrunksVM(w http.ResponseWriter, r *http.Request, u store.User, a store.User, base string) (vrevision.AgentTrunksVM, bool) {
	vm := vrevision.AgentTrunksVM{Handle: a.Handle, Base: base, Page: s.pageFor(w, r, u, textos.RevisionAgentesTroncosDe.T(r.Context(), a.Handle), "ajustes",
		vbase.Crumb{Label: textos.ComunAgentes.T(r.Context()), Href: "/ajustes/agentes"}, vbase.Crumb{Label: a.Handle, Href: base}, vbase.Crumb{Label: textos.BarraTroncos.T(r.Context())})}
	names, err := tokens.AgentTrunks(r.Context(), s.q, a.ID)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.RevisionAgentesTroncosNoLeimos.T(r.Context()), err.Error())
		return vm, false
	}
	vm.Status, vm.Set, vm.Value = trunksStatus(r.Context(), names), names != nil, strings.Join(names, "\n")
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
	s.render(w, r, http.StatusOK, vrevision.AgentTrunksPage(vm))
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
		vm.Error, vm.Value = vbase.Capitalize(idioma.Mensaje(ctx, err))+".", text
		s.render(w, r, http.StatusUnprocessableEntity, vrevision.AgentTrunksPage(vm))
		return
	}
	if formVal(r, "quitar") != "" || names == nil {
		s.finish(w, r, base+"/troncos", s.putAgentTrunks(ctx, c, a, nil), textos.RevisionAgentesTroncosSinLimiteHecho.T(ctx))
		return
	}
	s.finish(w, r, base+"/troncos", s.putAgentTrunks(ctx, c, a, names), textos.RevisionAgentesTroncosGuardados.T(ctx))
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
