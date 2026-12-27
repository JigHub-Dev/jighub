package web

// Copiar los ajustes de un proyecto a otros de la organización (docs/diseno/copiar-ajustes.md): se elige, se ve qué cambia y
// se aplica. Las reglas y los permisos están en internal/copiarajustes.

import (
	"net/http"
	"slices"
	"strings"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/copiarajustes"
	"jighub/internal/idioma"
	"jighub/internal/secciones"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) {
		const b = "/orgs/{org}/copiar-ajustes"
		g.HandleFunc("GET "+b, s.acct(s.copySettingsForm))
		g.HandleFunc("POST "+b, s.acct(s.copySettingsRun))
	})
	vbase.AuditLabels[audit.ProjectSettingsCopied] = textos.ProyectoAjustesAuditCopiados.En(idioma.ES)
}

func (s *Server) copier() *copiarajustes.Service {
	svc := &copiarajustes.Service{Q: s.q, Authz: s.authz, Accounts: s.accounts, Labels: s.labels}
	if s.com != nil {
		svc.Community = s.com
	}
	svc.Issues, svc.Proposals, svc.Automation = s.issues, s.props, s.automations
	return svc
}

func (s *Server) copySettingsVM(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller, req copiarajustes.Request) (vbase.CopySettingsVM, store.Organization, bool) {
	org, role, ok := s.loadOrg(w, r, c)
	if !ok {
		return vbase.CopySettingsVM{}, org, false
	}
	sources, targets, err := s.copier().Projects(r.Context(), c, org)
	if err != nil {
		s.logErr(r, err)
		s.fail(w, r, http.StatusInternalServerError, textos.ProyectoAjustesCopNoProyectos.T(r.Context()), textos.ProyectoAjustesRegRecarga.T(r.Context()))
		return vbase.CopySettingsVM{}, org, false
	}
	vm := vbase.CopySettingsVM{OrgVM: s.orgBase(w, r, u, c, org, role, "proyectos", textos.ProyectoAjustesCopTitulo.T(r.Context())), Max: copiarajustes.MaxProjects}
	for _, p := range sources {
		vm.Sources = append(vm.Sources, vbase.CopyChoice{Value: p.Slug, Label: p.Name + " (" + p.Slug + ")", Checked: p.Slug == req.Source})
	}
	for _, p := range targets {
		vm.Targets = append(vm.Targets, vbase.CopyChoice{Value: p.Slug, Label: p.Name + " (" + p.Slug + ")", Checked: slices.Contains(req.Targets, p.Slug)})
	}
	for _, k := range copiarajustes.Kinds {
		vm.Kinds = append(vm.Kinds, vbase.CopyChoice{Value: string(k), Label: vbase.CopyKindName(r.Context(), k), Checked: slices.Contains(req.Kinds, k)})
	}
	return vm, org, true
}

func (s *Server) copySettingsForm(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	vm, _, ok := s.copySettingsVM(w, r, u, c, copiarajustes.Request{Source: r.URL.Query().Get("origen"), Traducir: true})
	if !ok {
		return
	}
	s.render(w, r, http.StatusOK, vbase.CopySettingsPage(vm))
}

func (s *Server) copySettingsRun(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if !s.formOrFail(w, r) {
		return
	}
	req := copiarajustes.Request{Source: r.PostFormValue("origen"), Targets: r.PostForm["destino"], Traducir: true}
	for _, k := range r.PostForm["que"] {
		req.Kinds = append(req.Kinds, copiarajustes.Kind(k))
	}
	// Lo que la vista previa avisó que se encendería, como «proyecto:sección».
	req.TurnOn = map[string][]secciones.Section{}
	for _, v := range r.PostForm["encender"] {
		if slug, sec, ok := strings.Cut(v, ":"); ok {
			req.TurnOn[slug] = append(req.TurnOn[slug], secciones.Section(sec))
		}
	}
	vm, org, ok := s.copySettingsVM(w, r, u, c, req)
	if !ok {
		return
	}
	rep, err := s.copier().Run(r.Context(), c, org, req, r.PostFormValue("aplicar") == "si")
	status := http.StatusOK
	switch {
	case err == nil:
		vm.Report = &rep
	case isUserFacing(err):
		vm.Problem, status = idioma.Mensaje(r.Context(), err), accounts.HTTPStatus(err)
	default:
		s.logErr(r, err)
		vm.Problem, status = textos.ProyectoAjustesCopNoLeidos.T(r.Context()), http.StatusInternalServerError
	}
	s.render(w, r, status, vbase.CopySettingsPage(vm))
}
