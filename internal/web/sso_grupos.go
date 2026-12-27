package web

import (
	"net/http"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vcuentas"
)

// Grupos del proveedor: qué rol y qué equipo recibe quien entra (internal/accounts/sso_grupos.go). Va en la pantalla del SSO.

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, p *http.ServeMux) {
		g.HandleFunc("POST /orgs/{org}/seguridad/sso/grupos", s.acct(s.fresh(s.ssoGroupAdd)))
		g.HandleFunc("POST /orgs/{org}/seguridad/sso/grupos/atributo", s.acct(s.fresh(s.ssoGroupsAttr)))
		g.HandleFunc("POST /orgs/{org}/seguridad/sso/grupos/{id}/quitar", s.acct(s.fresh(s.ssoGroupRemove)))
	})
}

func (s *Server) ssoGroupDo(w http.ResponseWriter, r *http.Request, c accounts.Caller, done string, fn func(org store.Organization) error) {
	org, ok := s.ssoLoad(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	s.finish(w, r, vcuentas.SsoBase(org), fn(org), done)
}

func (s *Server) ssoGroupAdd(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	s.ssoGroupDo(w, r, c, textos.CuentasEmpresaSSOReglaAnadida.T(r.Context()), func(org store.Organization) error {
		in := accounts.SSOGroupRuleInput{Group: formVal(r, "grupo"), Role: authz.Role(formVal(r, "rol_grupo"))}
		if v := formVal(r, "equipo"); v != "" {
			id, err := uuid.Parse(v)
			if err != nil {
				return errString(textos.CuentasEmpresaSSOEquipoNo.T(r.Context()))
			}
			in.Team = id
		}
		return s.accounts.AddSSOGroupRule(r.Context(), c, org, in)
	})
}

func (s *Server) ssoGroupRemove(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	s.ssoGroupDo(w, r, c, textos.CuentasEmpresaSSOReglaQuitada.T(r.Context()), func(org store.Organization) error {
		return s.accounts.RemoveSSOGroupRule(r.Context(), c, org, id)
	})
}

func (s *Server) ssoGroupsAttr(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	s.ssoGroupDo(w, r, c, textos.CuentasEmpresaSSOAtributoOk.T(r.Context()), func(org store.Organization) error {
		return s.accounts.SetSSOGroupsAttr(r.Context(), c, org, formVal(r, "atributo"))
	})
}
