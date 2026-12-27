package web

import (
	"net/http"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

// navAjustes son las secciones de ajustes en una página que también ve quien no puede abrirlas: nil para esa persona.
func (s *Server) navAjustes(r *http.Request, ref vbase.ProjectRef, u *store.User, tab string) *vbase.ProjectSettingsVM {
	if u == nil {
		return nil
	}
	ctx, a, res := r.Context(), authz.ActorOf(*u), authz.ProjectRes(ref.Project)
	if !s.authz.Can(ctx, a, authz.ProjectSettings, res) {
		return nil
	}
	vm := &vbase.ProjectSettingsVM{Ref: ref, Tab: tab, CanAccess: s.authz.Can(ctx, a, authz.ProjectAccess, res), CanPush: s.pushOffered(ctx, ref)}
	vm.OrgRole, _ = s.authz.OrgRole(ctx, a, ref.Org.ID)
	return vm
}

func (s *Server) acctSettingsSearch(w http.ResponseWriter, r *http.Request, u store.User, _ accounts.Caller) {
	title := textos.AjustesBuscar.T(r.Context())
	s.render(w, r, http.StatusOK, vbase.BuscarCuentaPagina(s.pageFor(w, r, u, title, ""), r.URL.Query().Get("q")))
}

func (s *Server) projSettingsSearch(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	vm, _, ok := s.settingsBase(w, r, ref, u, "buscar", textos.AjustesBuscar.T(r.Context()))
	if !ok {
		return
	}
	s.render(w, r, http.StatusOK, vbase.BuscarProyectoPagina(vm, r.URL.Query().Get("q")))
}

func (s *Server) orgSettingsSearch(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, role, ok := s.loadOrg(w, r, c)
	if !ok {
		return
	}
	vm := s.orgBase(w, r, u, c, org, role, "buscar", textos.AjustesBuscar.T(r.Context()))
	s.render(w, r, http.StatusOK, vbase.BuscarOrgPagina(vm, r.URL.Query().Get("q")))
}
