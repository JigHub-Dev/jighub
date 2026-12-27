package web

// La congelación de toda una organización (docs/diseno/VENTANAS-DE-CONGELACION.md): un dueño la pone o la quita aquí y vale
// para cada proyecto. Lo que frena es la ventana de cada proyecto (internal/congelacion/organizacion.go).

import (
	"net/http"
	"strings"
	"unicode"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/congelacion"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vcodigo"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) {
		g.HandleFunc("GET /orgs/{org}/congelacion", s.acct(s.orgFreezePage))
		g.HandleFunc("POST /orgs/{org}/congelacion", s.acct(s.orgFreezeAdd))
		g.HandleFunc("POST /orgs/{org}/congelacion/{id}/quitar", s.acct(s.orgFreezeEnd))
	})
}

func (s *Server) orgFreezeShow(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller, org store.Organization, status int, form vcodigo.FreezeForm, problem string) {
	ctx := r.Context()
	windows, err := s.freeze.ListOrg(ctx, org.ID)
	if err != nil {
		s.logErr(r, err)
		s.fail(w, r, http.StatusInternalServerError, textos.EntregaANoLeerCongelaciones.T(ctx), textos.EntregaANoSeCambioRecarga.T(ctx))
		return
	}
	role, _ := s.authz.OrgRole(ctx, c.Actor, org.ID)
	vm := vcodigo.OrgFreezeVM{OrgVM: s.orgBase(w, r, u, c, org, role, "congelacion", textos.EntregaACongelacion.T(ctx)), Form: form, Error: problem}
	now := s.freeze.Now()
	for _, x := range windows {
		scope := textos.EntregaACadaProyecto.T(ctx)
		if x.Trunk != "" {
			scope = textos.EntregaATroncoPrincipalCada.T(ctx)
		}
		n := textos.EntregaAProyectos.T(ctx, x.Projects)
		row := vcodigo.OrgFreezeRow{ID: x.ID.String(), Scope: scope, From: textos.EntregaACuando(ctx, x.Starts), Until: textos.EntregaACuando(ctx, x.Ends),
			Reason: x.Reason, By: x.CreatedBy, Projects: n, Active: x.Active(now), Weekly: x.Weekly}
		if len(x.ExemptHandles) > 0 {
			row.Exempt = "@" + strings.Join(x.ExemptHandles, ", @")
		}
		vm.Rows = append(vm.Rows, row)
	}
	s.render(w, r, status, vcodigo.OrgFreezePageView(vm))
}

func (s *Server) orgFreezePage(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, ok := s.loadOrgRules(w, r, c)
	if !ok {
		return
	}
	s.orgFreezeShow(w, r, u, c, org, http.StatusOK, vcodigo.FreezeForm{}, "")
}

func (s *Server) orgFreezeAdd(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, ok := s.loadOrgRules(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	f := vcodigo.FreezeForm{Trunk: formVal(r, "tronco"), From: formVal(r, "desde"), Until: formVal(r, "hasta"), Reason: formVal(r, "motivo"), Exempt: formVal(r, "excepciones"), Weekly: formVal(r, "semanal") != ""}
	from, good := freezeTime(f.From)
	until, good2 := freezeTime(f.Until)
	if !good || !good2 {
		s.orgFreezeShow(w, r, u, c, org, statusRejected, f, textos.EntregaAEscribeFechas.T(r.Context()))
		return
	}
	who := strings.FieldsFunc(f.Exempt, func(x rune) bool { return x == ',' || x == ';' || unicode.IsSpace(x) })
	win, err := s.freeze.CreateOrg(r.Context(), c, org, congelacion.Input{Trunk: f.Trunk, Starts: from, Ends: until, Reason: f.Reason, Exempt: who, Weekly: f.Weekly})
	if err != nil {
		if accounts.KindOf(err) == 0 {
			s.logErr(r, err)
			s.orgFreezeShow(w, r, u, c, org, http.StatusInternalServerError, f, textos.EntregaANoGuardoCongelacion.T(r.Context()))
			return
		}
		s.orgFreezeShow(w, r, u, c, org, statusRejected, f, textos.EntregaAMensaje(r.Context(), err))
		return
	}
	s.finish(w, r, "/orgs/"+org.Slug+"/congelacion", nil, textos.EntregaACongelacionPuesta.T(r.Context(), textos.EntregaACuando(r.Context(), win.Ends)))
}

func (s *Server) orgFreezeEnd(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, ok := s.loadOrgRules(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	err = s.freeze.EndOrg(r.Context(), c, org, id)
	s.finish(w, r, "/orgs/"+org.Slug+"/congelacion", textos.EntregaAVisto(r.Context(), err), textos.EntregaACongelacionQuitada.T(r.Context()))
}
