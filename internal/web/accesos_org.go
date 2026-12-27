package web

// Los accesos que alcanzan una organización y quitarle a uno el acceso solo a ella (internal/tokens/accesos_org.go). Solo
// dueños; quitar pide confirmar la identidad.

import (
	"net/http"
	"net/url"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/tokens"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcuentas"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) {
		g.HandleFunc("GET /orgs/{org}/accesos/tokens", s.acct(s.orgTokenAccessPage))
		g.HandleFunc("POST /orgs/{org}/accesos/tokens/{id}/quitar", s.acct(s.fresh(s.orgTokenAccessCut)))
		g.HandleFunc("POST /orgs/{org}/accesos/tokens/quitar-todo", s.acct(s.fresh(s.orgTokenAccessCutAll)))
		g.HandleFunc("POST /orgs/{org}/accesos/tokens/{id}/aprobar", s.acct(s.fresh(s.orgTokenAccessApprove)))
		g.HandleFunc("POST /orgs/{org}/accesos/tokens/aprobacion", s.acct(s.fresh(s.orgTokenApprovalSet)))
		g.HandleFunc("POST /orgs/{org}/accesos/tokens/tope-agentes", s.acct(s.fresh(s.orgAgentCeilingSet)))
	})
	vbase.AuditText(audit.TokenOrgApproved, textos.CuentasEmpresaAuditAprobarAcceso)
	vbase.AuditText(audit.TokenApprovalChanged, textos.CuentasEmpresaAuditAprobacion)
	vbase.AuditText(audit.AgentCeilingChanged, textos.CuentasEmpresaAuditTopeAgentes)
}

func (s *Server) orgTokenAccessPage(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if _, ok := s.loadOrgSecurity(w, r, c); !ok {
		return
	}
	org, role, ok := s.loadOrg(w, r, c)
	if !ok {
		return
	}
	account := accountName(r.URL.Query().Get("cuenta"))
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
	s.render(w, r, http.StatusOK, vcuentas.OrgTokenAccessView(vcuentas.OrgTokenAccessVM{
		OrgVM: s.orgBase(w, r, u, c, org, role, "accesos", textos.CuentasEmpresaTokensTitulo.T(r.Context())),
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
	s.finish(w, r, "/orgs/"+org.Slug+"/accesos/tokens", err, textos.CuentasEmpresaTokensCortado.T(r.Context(), org.Name))
}

// orgTokenAccessCutAll quita de una vez todo lo que una cuenta tiene llegando a la organización: lo mismo, acceso por acceso,
// que con el botón de cada fila.
func (s *Server) orgTokenAccessCutAll(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, ok := s.loadOrgSecurity(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	account := accountName(r.PostFormValue("cuenta"))
	if account == "" { // nunca los de toda la organización
		s.notFound(w, r)
		return
	}
	list, truncated, err := s.tokens.OrgReaching(r.Context(), c, org, tokens.OrgAccessFilter{Account: account})
	if err != nil {
		s.failClosed(w, r, err)
		return
	}
	n := 0
	for _, a := range list {
		err = s.tokens.CutOrgAccess(r.Context(), c, org, a.ID)
		if accounts.KindOf(err) == accounts.KindNotFound { // se cerró mientras tanto
			err = nil
			continue
		}
		if err != nil {
			break
		}
		n++
	}
	msg := textos.CuentasCortarOrgHecho.T(r.Context(), n, account)
	if truncated { // quedan más: la página lo dice y el botón vuelve a salir
		msg += " " + textos.CuentasEmpresaTokensMasAccesos.T(r.Context())
	}
	s.finish(w, r, "/orgs/"+org.Slug+"/accesos/tokens?cuenta="+url.QueryEscape(account), err, msg)
}

func accountName(v string) string {
	return strings.ToLower(strings.TrimPrefix(strings.TrimSpace(v), "@"))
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
	s.finish(w, r, "/orgs/"+org.Slug+"/accesos/tokens", err, textos.CuentasEmpresaTokensAprobado.T(r.Context(), org.Name))
}

func (s *Server) orgTokenApprovalSet(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, ok := s.loadOrgSecurity(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	on := r.PostFormValue("exigir") == "si"
	msg := textos.CuentasEmpresaTokensSinEspera.T(r.Context())
	if on {
		msg = textos.CuentasEmpresaTokensConEspera.T(r.Context())
	}
	err := s.tokens.SetApprovalRequired(r.Context(), c, org, on)
	s.finish(w, r, "/orgs/"+org.Slug+"/accesos/tokens", err, msg)
}

func (s *Server) orgAgentCeilingSet(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, ok := s.loadOrgSecurity(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	err := s.tokens.SetAgentCeiling(r.Context(), c, org, authz.Role(r.PostFormValue("tope")))
	s.finish(w, r, "/orgs/"+org.Slug+"/accesos/tokens", err, textos.CuentasEmpresaTokensTopeListo.T(r.Context()))
}
