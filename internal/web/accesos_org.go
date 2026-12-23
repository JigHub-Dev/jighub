package web

// Los accesos que alcanzan una organización y quitarle a uno el acceso solo a ella (internal/tokens/accesos_org.go). Solo
// dueños; quitar pide confirmar la identidad.

import (
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/store"
	"jighub/internal/tokens"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) {
		g.HandleFunc("GET /orgs/{org}/accesos/tokens", s.acct(s.orgTokenAccessPage))
		g.HandleFunc("POST /orgs/{org}/accesos/tokens/{id}/quitar", s.acct(s.fresh(s.orgTokenAccessCut)))
		g.HandleFunc("POST /orgs/{org}/accesos/tokens/{id}/aprobar", s.acct(s.fresh(s.orgTokenAccessApprove)))
		g.HandleFunc("POST /orgs/{org}/accesos/tokens/aprobacion", s.acct(s.fresh(s.orgTokenApprovalSet)))
		g.HandleFunc("POST /orgs/{org}/accesos/tokens/tope-agentes", s.acct(s.fresh(s.orgAgentCeilingSet)))
	})
	auditLabels[audit.TokenOrgApproved] = "Aprobó un acceso para la organización"
	auditLabels[audit.TokenApprovalChanged] = "Cambió si los accesos nuevos esperan aprobación"
	auditLabels[audit.AgentCeilingChanged] = "Cambió los permisos máximos de los agentes"
}

// OrgTokenAccessVM es la página. Account es la cuenta por la que se filtra.
type OrgTokenAccessVM struct {
	OrgVM
	List      []tokens.OrgAccess
	Truncated bool
	Account   string
	// ApprovalSince: desde cuándo se exige aprobar los accesos; cero, no se exige.
	ApprovalSince time.Time
	// AgentTop: el rol máximo de los agentes; vacío, sin tope.
	AgentTop authz.Role
}

func (s *Server) orgTokenAccessPage(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if _, ok := s.loadOrgSecurity(w, r, c); !ok {
		return
	}
	org, role, ok := s.loadOrg(w, r, c)
	if !ok {
		return
	}
	account := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(r.URL.Query().Get("cuenta")), "@"))
	list, truncated, err := s.tokens.OrgReaching(r.Context(), c, org, tokens.OrgAccessFilter{Account: account})
	if err != nil {
		s.failClosed(w, r, err)
		return
	}
	since, err := s.tokens.ApprovalSince(r.Context(), c, org)
	if err != nil {
		s.failClosed(w, r, err)
		return
	}
	top, err := s.tokens.AgentCeiling(r.Context(), c, org)
	if err != nil {
		s.failClosed(w, r, err)
		return
	}
	noStore(w)
	s.render(w, r, http.StatusOK, orgTokenAccessView(OrgTokenAccessVM{
		OrgVM: s.orgBase(w, r, u, c, org, role, "accesos", "Accesos que alcanzan la organización"),
		List:  list, Truncated: truncated, Account: account, ApprovalSince: since, AgentTop: top}))
}

func (s *Server) orgTokenAccessCut(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, ok := s.loadOrgSecurity(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	err = s.tokens.CutOrgAccess(r.Context(), c, org, id)
	s.finish(w, r, "/orgs/"+org.Slug+"/accesos/tokens", err, "Ese acceso ya no entra en "+org.Name+". En las demás organizaciones sigue igual.")
}

// orgAccessKind dice qué es la fila.
func orgAccessKind(a tokens.OrgAccess) string {
	what := "Token"
	switch a.Kind {
	case "sesion":
		what = "Sesión de aplicación o de terminal"
	case "ci":
		what = "Política de CI"
	}
	if a.Name != "" {
		what += " «" + a.Name + "»"
	}
	return what
}

// orgAccessReach dice a qué llega dentro de la organización.
func orgAccessReach(a tokens.OrgAccess) string {
	if a.AllProjects {
		return "Sin lista de proyectos: llega a todo lo que la cuenta alcance aquí."
	}
	if len(a.Projects) == 0 {
		return "Ningún proyecto de esta organización en su lista."
	}
	return "Proyectos: " + strings.Join(a.Projects, ", ") + "."
}

func (s *Server) orgTokenAccessApprove(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, ok := s.loadOrgSecurity(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	err = s.tokens.ApproveOrgAccess(r.Context(), c, org, id)
	s.finish(w, r, "/orgs/"+org.Slug+"/accesos/tokens", err, "Aprobado: ese acceso ya entra en "+org.Name+".")
}

func (s *Server) orgTokenApprovalSet(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, ok := s.loadOrgSecurity(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	on := r.PostFormValue("exigir") == "si"
	msg := "Los accesos ya no esperan aprobación."
	if on {
		msg = "Desde ahora, los accesos nuevos esperan aprobación."
	}
	err := s.tokens.SetApprovalRequired(r.Context(), c, org, on)
	s.finish(w, r, "/orgs/"+org.Slug+"/accesos/tokens", err, msg)
}

// agentTops son las opciones del tope; la vacía lo quita.
var agentTops = []struct {
	Role  authz.Role
	Label string
}{
	{authz.RoleNone, "Sin tope: lo que diga su rol"},
	{authz.RoleReader, "Lector: leen, comentan y proponen, no entran cambios"},
	{authz.RoleContributor, "Contribuidor: además entran cambios"},
	{authz.RoleMaintainer, "Mantenedor: además aprueban y cambian ajustes"},
}

func (s *Server) orgAgentCeilingSet(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, ok := s.loadOrgSecurity(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	err := s.tokens.SetAgentCeiling(r.Context(), c, org, authz.Role(r.PostFormValue("tope")))
	s.finish(w, r, "/orgs/"+org.Slug+"/accesos/tokens", err, "Guardado el tope de los agentes.")
}
