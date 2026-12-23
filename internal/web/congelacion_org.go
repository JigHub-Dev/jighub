package web

// La congelación de toda una organización (docs/diseno/VENTANAS-DE-CONGELACION.md): un dueño la pone o la quita aquí y vale
// para cada proyecto. Lo que frena es la ventana de cada proyecto (internal/congelacion/organizacion.go).

import (
	"net/http"
	"strconv"
	"strings"
	"unicode"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/congelacion"
	"jighub/internal/store"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) {
		g.HandleFunc("GET /orgs/{org}/congelacion", s.acct(s.orgFreezePage))
		g.HandleFunc("POST /orgs/{org}/congelacion", s.acct(s.orgFreezeAdd))
		g.HandleFunc("POST /orgs/{org}/congelacion/{id}/quitar", s.acct(s.orgFreezeEnd))
	})
}

// OrgFreezeVM es la página «Congelación» de una organización.
type OrgFreezeVM struct {
	OrgVM
	Rows  []OrgFreezeRow
	Form  FreezeForm
	Error string
}

// OrgFreezeRow es una congelación de la organización en la página.
type OrgFreezeRow struct {
	ID, Scope, From, Until, Reason, By, Projects string
	Active, Weekly                               bool
	Exempt                                       string
}

func (s *Server) orgFreezeShow(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller, org store.Organization, status int, form FreezeForm, problem string) {
	ctx := r.Context()
	windows, err := s.freeze.ListOrg(ctx, org.ID)
	if err != nil {
		s.logErr(r, err)
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer las congelaciones", "No se cambió nada. Vuelve a cargar la página.")
		return
	}
	role, _ := s.authz.OrgRole(ctx, c.Actor, org.ID)
	vm := OrgFreezeVM{OrgVM: s.orgBase(w, r, u, c, org, role, "reglas", "Congelación"), Form: form, Error: problem}
	now := s.freeze.Now()
	for _, x := range windows {
		scope := "Cada proyecto entero"
		if x.Trunk != "" {
			scope = "El tronco principal de cada proyecto"
		}
		n := strconv.Itoa(x.Projects) + " proyectos"
		if x.Projects == 1 {
			n = "1 proyecto"
		}
		row := OrgFreezeRow{ID: x.ID.String(), Scope: scope, From: congelacion.When(x.Starts), Until: congelacion.When(x.Ends),
			Reason: x.Reason, By: x.CreatedBy, Projects: n, Active: x.Active(now), Weekly: x.Weekly}
		if len(x.ExemptHandles) > 0 {
			row.Exempt = "@" + strings.Join(x.ExemptHandles, ", @")
		}
		vm.Rows = append(vm.Rows, row)
	}
	s.render(w, r, status, orgFreezePageView(vm))
}

func (s *Server) orgFreezePage(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, ok := s.loadOrgRules(w, r, c)
	if !ok {
		return
	}
	s.orgFreezeShow(w, r, u, c, org, http.StatusOK, FreezeForm{}, "")
}

func (s *Server) orgFreezeAdd(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, ok := s.loadOrgRules(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	f := FreezeForm{Trunk: formVal(r, "tronco"), From: formVal(r, "desde"), Until: formVal(r, "hasta"), Reason: formVal(r, "motivo"), Exempt: formVal(r, "excepciones"), Weekly: formVal(r, "semanal") != ""}
	from, good := freezeTime(f.From)
	until, good2 := freezeTime(f.Until)
	if !good || !good2 {
		s.orgFreezeShow(w, r, u, c, org, statusRejected, f, "Escribe las fechas como día y hora, en UTC.")
		return
	}
	who := strings.FieldsFunc(f.Exempt, func(x rune) bool { return x == ',' || x == ';' || unicode.IsSpace(x) })
	win, err := s.freeze.CreateOrg(r.Context(), c, org, congelacion.Input{Trunk: f.Trunk, Starts: from, Ends: until, Reason: f.Reason, Exempt: who, Weekly: f.Weekly})
	if err != nil {
		if accounts.KindOf(err) == 0 {
			s.logErr(r, err)
			s.orgFreezeShow(w, r, u, c, org, http.StatusInternalServerError, f, "No se pudo guardar la congelación. No cambió nada.")
			return
		}
		s.orgFreezeShow(w, r, u, c, org, statusRejected, f, err.Error())
		return
	}
	s.finish(w, r, "/orgs/"+org.Slug+"/congelacion", nil, "Congelación puesta hasta el "+congelacion.When(win.Ends)+".")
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
	s.finish(w, r, "/orgs/"+org.Slug+"/congelacion", err, "Congelación quitada de todos los proyectos.")
}
