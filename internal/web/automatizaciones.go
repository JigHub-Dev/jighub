package web

// Ajustes → Automatizaciones (docs/diseno/AUTOMATIZACIONES.md). Los permisos los comprueba internal/automations en cada
// operación; settingsBase ya pide `project.settings` para ver la pantalla.

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/automations"
	"jighub/internal/idioma"
	"jighub/internal/issues"
	"jighub/internal/nombres"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vtrabajo"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, _, p *http.ServeMux) {
		p.HandleFunc("GET /{org}/{proj}/ajustes/automatizaciones", s.project(s.automationsPage))
		p.HandleFunc("POST /{org}/{proj}/ajustes/automatizaciones", s.project(s.writer(authz.ProjectSettings, s.automationCreate)))
		p.HandleFunc("POST /{org}/{proj}/ajustes/automatizaciones/{id}/{accion}", s.project(s.writer(authz.ProjectSettings, s.automationAction)))
	})
}

// wireAutomations crea el servicio y lo conecta a la API.
func (s *Server) wireAutomations() {
	s.automations = automations.New(s.pool, s.q, s.authz, s.issues, s.labels, s.conv)
	s.automations.Catalog = s.ruleCatalog
	s.api.SetAutomations(api.AutomationTools{Automations: s.automations})
}

// ruleCatalog son las plantillas con las que una regla abre issues. Del proyecto `perfil` solo se heredan si las puede leer
// cualquiera que lea p: la regla no tiene a nadie mirando y su texto queda en el issue.
func (s *Server) ruleCatalog(ctx context.Context, p store.Project) (issues.Catalog, error) {
	own, err := issues.LoadCatalog(ctx, s.jd, p)
	if err != nil || own.Own || nombres.SameProject(p.Slug, perfilProject) {
		return own, err
	}
	pr, err := s.q.GetProject(ctx, store.GetProjectParams{OrgID: p.OrgID, Slug: perfilProject})
	if err != nil || pr.ID == p.ID || pr.JigdDoubtMs != nil ||
		!(pr.Visibility == authz.VisPublic || pr.Visibility == authz.VisInternal && p.Visibility != authz.VisPublic) {
		return own, nil
	}
	org, err := s.q.GetOrg(ctx, p.OrgID)
	if err != nil {
		return own, nil
	}
	profile, err := issues.LoadCatalog(ctx, s.jd, pr)
	if err != nil {
		return own, nil
	}
	return issues.Inherited(own, profile, org.Slug+"/"+pr.Slug), nil
}

// Automations es el servicio de automatizaciones; la cola lo aplica cada minuto.
func (s *Server) Automations() *automations.Service { return s.automations }

func autoFormFrom(v url.Values) vtrabajo.AutoForm {
	return vtrabajo.AutoForm{Kind: v.Get("nueva"), Label: v.Get("etiqueta"), Assignee: strings.TrimSpace(v.Get("asignar")),
		Days: strings.TrimSpace(v.Get("dias")),
		When: v.Get("cuando"), AddLabel: v.Get("poner"), Priority: v.Get("prioridad")}
}

func (s *Server) automationsPage(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	base, c, ok := s.settingsBase(w, r, ref, u, "automatizaciones", textos.IssuesTAutomations.T(r.Context()))
	if !ok {
		return
	}
	ctx := r.Context()
	vm := vtrabajo.AutomationsVM{PS: base, Base: ref.Base() + "/ajustes/automatizaciones", Form: autoFormFrom(r.URL.Query())}
	if err := s.automationsFill(ctx, &vm, c.Actor, ref); err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.IssuesTReadAutomationsFail.T(r.Context()), textos.IssuesTOurFault.T(r.Context()))
		return
	}
	if r.URL.Query().Get("ver") == "1" && vtrabajo.AutoKindTitle(ctx, vm.Form.Kind) != "" {
		p, err := s.automations.Preview(ctx, c.Actor, convProject(ref), vm.Form.Input())
		switch {
		case automations.UserError(err):
			vm.Error = vbase.Capitalize(idioma.Mensaje(ctx, err)) + "."
		case err != nil:
			s.fail(w, r, http.StatusInternalServerError, textos.IssuesTPreviewFail.T(r.Context()), textos.IssuesTOurFault.T(r.Context()))
			return
		default:
			vm.Preview = &p
		}
	}
	s.render(w, r, http.StatusOK, vtrabajo.AutomationsSettingsPage(vm))
}

func (s *Server) automationsFill(ctx context.Context, vm *vtrabajo.AutomationsVM, actor authz.Actor, ref vbase.ProjectRef) error {
	cp := convProject(ref)
	var err error
	if vm.Rules, err = s.automations.List(ctx, actor, cp); err != nil {
		return err
	}
	runs, err := s.automations.Runs(ctx, actor, cp, 50)
	if err != nil {
		return err
	}
	names := map[uuid.UUID]string{}
	for _, x := range vm.Rules {
		names[x.ID] = textos.IssuesTWhenThen.T(ctx, x.WhenIn(ctx), x.ThenIn(ctx))
	}
	for _, x := range runs {
		rule := names[x.Rule]
		if x.Rule == uuid.Nil {
			rule = textos.IssuesTDeletedRule.T(ctx)
		}
		vm.Runs = append(vm.Runs, vtrabajo.AutoRunRow{Run: x, Rule: rule, Href: ref.Base() + "/issues/" + strconv.Itoa(x.Issue)})
	}
	switch vm.Form.Kind {
	case "asignar", "etiquetar", "encolar", "plazo":
		list, err := s.labels.Effective(ctx, cp)
		if err != nil {
			return err
		}
		for _, l := range list {
			vm.Labels = append(vm.Labels, l.Name)
		}
	case "avisar":
		if vm.Form.Days == "" {
			vm.Form.Days = "14"
		}
	}
	if vm.Form.Kind == "asignar" {
		list, err := s.issues.Candidates(ctx, cp)
		if err != nil {
			return err
		}
		for _, x := range list {
			vm.People = append(vm.People, x.Name)
		}
	}
	return nil
}

func (s *Server) automationCreate(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	c, ok := s.projectCaller(w, r, &u)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	f := autoFormFrom(r.PostForm)
	_, err := s.automations.Create(automations.WithIP(r.Context(), c.IP), c.Actor, convProject(ref), f.Input())
	s.finish(w, r, ref.Base()+"/ajustes/automatizaciones", automationErrIn(r.Context(), err), textos.IssuesTRuleCreated.T(r.Context()))
}

func (s *Server) automationAction(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	c, ok := s.projectCaller(w, r, &u)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	var msg string
	var changed bool
	ctx, cp := automations.WithIP(r.Context(), c.IP), convProject(ref)
	switch r.PathValue("accion") {
	case "pausar":
		if changed, err = s.automations.SetEnabled(ctx, c.Actor, cp, id, false); changed {
			msg = textos.IssuesTRulePaused.T(r.Context())
		} else {
			msg = textos.IssuesTRuleAlreadyOff.T(r.Context())
		}
	case "encender":
		if changed, err = s.automations.SetEnabled(ctx, c.Actor, cp, id, true); changed {
			msg = textos.IssuesTRuleOn.T(r.Context())
		} else {
			msg = textos.IssuesTRuleAlreadyOn.T(r.Context())
		}
	case "borrar":
		err, msg = s.automations.Delete(ctx, c.Actor, cp, id), textos.IssuesTRuleDeleted.T(r.Context())
	default:
		s.notFound(w, r)
		return
	}
	s.finish(w, r, ref.Base()+"/ajustes/automatizaciones", automationErrIn(r.Context(), err), msg)
}

// automationErr deja que finish enseñe los errores que puede leer quien pidió la regla.
func automationErr(err error) error {
	if automations.UserError(err) {
		return errString(vbase.Capitalize(err.Error()) + ".")
	}
	return err
}

// automationErrIn es automationErr en el idioma de ctx.
func automationErrIn(ctx context.Context, err error) error {
	if automations.UserError(err) {
		return errString(vbase.Capitalize(idioma.Mensaje(ctx, err)) + ".")
	}
	return err
}
