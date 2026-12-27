package web

// Comparar la configuración de dos organizaciones de la misma dueña y copiar la de una en la otra (internal/copiarorg). La
// organización de la dirección es la que cambia; «desde» es la de origen.

import (
	"context"
	"net/http"
	"strings"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/copiarorg"
	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) {
		const b = "/orgs/{org}/copiar-configuracion"
		g.HandleFunc("GET "+b, s.acct(s.orgConfigCompare))
		g.HandleFunc("POST "+b, s.acct(s.fresh(s.orgConfigApply)))
	})
	vbase.AuditLabels[audit.OrgConfigCopied] = textos.OrgBAuditCopio.En(idioma.ES)
}

func (s *Server) orgCopier(ctx context.Context) *copiarorg.Service {
	return &copiarorg.Service{Q: s.q, Authz: s.authz, Accounts: s.accounts, Tokens: s.tokens, Lang: idioma.Actual(ctx)}
}

// orgConfigBase arma la página. A quien no es dueño de la organización no le existe.
func (s *Server) orgConfigBase(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) (vbase.OrgConfigVM, store.Organization, bool) {
	org, role, ok := s.loadOrg(w, r, c)
	if !ok {
		return vbase.OrgConfigVM{}, org, false
	}
	if role != authz.RoleOwner {
		s.notFound(w, r)
		return vbase.OrgConfigVM{}, org, false
	}
	return vbase.OrgConfigVM{OrgVM: s.orgBase(w, r, u, c, org, role, "seguridad", textos.OrgBCopiarConfig.T(r.Context()))}, org, true
}

// orgConfigReport compara y deja en la página la comparación o por qué no salió.
func (s *Server) orgConfigReport(r *http.Request, c accounts.Caller, org store.Organization, vm *vbase.OrgConfigVM) int {
	rep, err := s.orgCopier(r.Context()).Compare(r.Context(), c, vm.From, org)
	switch {
	case err == nil:
		vm.Report = &rep
		return http.StatusOK
	case isUserFacing(err):
		vm.Problem = idioma.Mensaje(r.Context(), err)
		return accounts.HTTPStatus(err)
	}
	s.logErr(r, err)
	vm.Problem = textos.OrgBNoComparar.T(r.Context())
	return http.StatusInternalServerError
}

func (s *Server) orgConfigCompare(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	vm, org, ok := s.orgConfigBase(w, r, u, c)
	if !ok {
		return
	}
	status := http.StatusOK
	if vm.From = strings.TrimSpace(r.URL.Query().Get("desde")); vm.From != "" {
		status = s.orgConfigReport(r, c, org, &vm)
	}
	s.render(w, r, status, vbase.OrgConfigPage(vm))
}

func (s *Server) orgConfigApply(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if !s.formOrFail(w, r) {
		return
	}
	vm, org, ok := s.orgConfigBase(w, r, u, c)
	if !ok {
		return
	}
	vm.From = strings.TrimSpace(r.PostFormValue("desde"))
	res, err := s.orgCopier(r.Context()).Apply(r.Context(), c, vm.From, org, r.PostForm["cambio"])
	status := http.StatusOK
	switch {
	case err == nil:
		vm.Result = &res
		// Lo que queda distinto se vuelve a leer, con la organización como ha quedado.
		if now, err := s.q.GetOrgBySlug(r.Context(), org.Slug); err == nil {
			org, vm.Org = now, now
		}
		status = s.orgConfigReport(r, c, org, &vm)
	case isUserFacing(err):
		vm.Problem, status = idioma.Mensaje(r.Context(), err), accounts.HTTPStatus(err)
	default:
		s.logErr(r, err)
		vm.Problem, status = textos.OrgBFalloAMedias.T(r.Context()), http.StatusInternalServerError
	}
	s.render(w, r, status, vbase.OrgConfigPage(vm))
}
