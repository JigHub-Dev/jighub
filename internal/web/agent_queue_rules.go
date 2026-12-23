package web

// «Reglas de la cola» de un agente (docs/diseno/COLA-DE-AGENTES.md): qué issues de las colas puede tomar, por etiqueta y por
// carpeta. Obligan, al revés que lo que el agente declara al pedir. Las ve y las cambia quien gestiona el agente (loadAgent: su
// responsable o quien administra la organización responsable), nunca un agente.

import (
	"context"
	"log/slog"
	"net/http"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/issues"
	"jighub/internal/store"
)

func init() {
	auditLabels[audit.AgentQueueRulesSet] = "Cambió qué puede tomar un agente de las colas"
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, p *http.ServeMux) {
		for _, base := range []string{"/ajustes/agentes/{handle}", "/orgs/{org}/agentes/{handle}"} {
			g.HandleFunc("GET "+base+"/cola", s.acct(s.agentQueueRulesView))
			g.HandleFunc("POST "+base+"/cola", s.acct(s.agentQueueRulesSave))
		}
	})
}

// AgentQueueRulesVM es la página.
type AgentQueueRulesVM struct {
	Page
	Handle, Base    string // Base: la página del agente
	Labels, Folders string // una por línea
	Status, Error   string
	Set             bool
}

func queueRulesStatus(r issues.QueueRules) string {
	if !r.Set() {
		return "Sin reglas: puede tomar cualquier issue de las colas a las que llegue."
	}
	return "Solo puede tomar issues " + r.Text() + "."
}

// agentQueueRulesSummary es la línea de la página del agente.
func (s *Server) agentQueueRulesSummary(ctx context.Context, agent uuid.UUID) string {
	r, err := s.issues.AgentQueueRules(ctx, agent)
	if err != nil {
		slog.WarnContext(ctx, "reglas de la cola: no se pudieron leer", "agente", agent, "error", err)
		return "No se pudieron leer las reglas."
	}
	return queueRulesStatus(r)
}

func (s *Server) agentQueueRulesVM(w http.ResponseWriter, r *http.Request, u store.User, a store.User, base string) (AgentQueueRulesVM, bool) {
	vm := AgentQueueRulesVM{Handle: a.Handle, Base: base, Page: s.pageFor(w, r, u, "Reglas de la cola de "+a.Handle, "ajustes",
		Crumb{Label: "Agentes", Href: "/ajustes/agentes"}, Crumb{Label: a.Handle, Href: base}, Crumb{Label: "Cola"})}
	rules, err := s.issues.AgentQueueRules(r.Context(), a.ID)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer las reglas del agente", err.Error())
		return vm, false
	}
	vm.Status, vm.Set = queueRulesStatus(rules), rules.Set()
	vm.Labels, vm.Folders = strings.Join(rules.Labels, "\n"), strings.Join(rules.Folders, "\n")
	return vm, true
}

func (s *Server) agentQueueRulesView(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	a, base, ok := s.loadAgent(w, r, c)
	if !ok {
		return
	}
	vm, ok := s.agentQueueRulesVM(w, r, u, a, base)
	if !ok {
		return
	}
	s.render(w, r, http.StatusOK, agentQueueRulesPage(vm))
}

func (s *Server) agentQueueRulesSave(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if !s.formOrFail(w, r) {
		return
	}
	a, base, ok := s.loadAgent(w, r, c)
	if !ok {
		return
	}
	ctx := r.Context()
	labels, folders := formVal(r, "etiquetas"), formVal(r, "carpetas")
	rules, err := issues.ParseQueueRules(labels, folders)
	if err != nil {
		vm, ok := s.agentQueueRulesVM(w, r, u, a, base)
		if !ok {
			return
		}
		vm.Error, vm.Labels, vm.Folders = capitalize(err.Error())+".", labels, folders
		s.render(w, r, http.StatusUnprocessableEntity, agentQueueRulesPage(vm))
		return
	}
	if formVal(r, "quitar") != "" {
		rules = issues.QueueRules{}
	}
	msg := "Sin reglas: puede tomar cualquier issue."
	if rules.Set() {
		msg = "Reglas guardadas."
	}
	s.finish(w, r, base+"/cola", s.putAgentQueueRules(ctx, c, a, rules), msg)
}

// putAgentQueueRules pone las reglas de la cola de un agente y lo apunta. Quien llama ya comprobó que c lo gestiona.
func (s *Server) putAgentQueueRules(ctx context.Context, c accounts.Caller, a store.User, rules issues.QueueRules) error {
	err := s.issues.SetAgentQueueRules(ctx, a.ID, c.Actor.ID, rules)
	if err == nil {
		s.audit.Log(ctx, audit.Event{OrgID: a.ResponsibleOrgID, Action: audit.AgentQueueRulesSet, ResourceKind: "agent", ResourceID: a.Handle, IP: c.IP,
			Detail: map[string]any{"etiquetas": rules.Labels, "carpetas": rules.Folders}}.By(c.Actor))
	}
	return err
}
