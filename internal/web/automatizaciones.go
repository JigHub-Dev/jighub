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
	"jighub/internal/issues"
	"jighub/internal/nombres"
	"jighub/internal/store"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vtrabajo"
)

// maxFormBoards acota las consultas de campos al pintar el formulario de «mover».
const maxFormBoards = 30

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, _, p *http.ServeMux) {
		p.HandleFunc("GET /{org}/{proj}/ajustes/automatizaciones", s.project(s.automationsPage))
		p.HandleFunc("POST /{org}/{proj}/ajustes/automatizaciones", s.project(s.writer(authz.ProjectSettings, s.automationCreate)))
		p.HandleFunc("POST /{org}/{proj}/ajustes/automatizaciones/{id}/{accion}", s.project(s.writer(authz.ProjectSettings, s.automationAction)))
	})
}

// wireAutomations crea el servicio y lo conecta a la API. Va después de wireBoards, que crea el de tableros.
func (s *Server) wireAutomations() {
	s.automations = automations.New(s.pool, s.q, s.authz, s.issues, s.labels, s.boards.svc, s.conv)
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
		Days: strings.TrimSpace(v.Get("dias")), Board: v.Get("tablero"), Column: v.Get("columna"),
		When: v.Get("cuando"), AddLabel: v.Get("poner"), Priority: v.Get("prioridad")}
}

func (s *Server) automationsPage(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	base, c, ok := s.settingsBase(w, r, ref, u, "automatizaciones", "Automatizaciones")
	if !ok {
		return
	}
	ctx := r.Context()
	vm := vtrabajo.AutomationsVM{PS: base, Base: ref.Base() + "/ajustes/automatizaciones", Form: autoFormFrom(r.URL.Query())}
	if err := s.automationsFill(ctx, &vm, c.Actor, ref); err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No se pudieron leer las automatizaciones", "Es un fallo nuestro; inténtalo de nuevo.")
		return
	}
	if r.URL.Query().Get("ver") == "1" && vtrabajo.AutoKindTitle(vm.Form.Kind) != "" {
		p, err := s.automations.Preview(ctx, c.Actor, convProject(ref), vm.Form.Input())
		switch {
		case automations.UserError(err):
			vm.Error = vbase.Capitalize(err.Error()) + "."
		case err != nil:
			s.fail(w, r, http.StatusInternalServerError, "No se pudo calcular a qué afecta", "Es un fallo nuestro; inténtalo de nuevo.")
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
		names[x.ID] = "Cuando " + x.When() + ", " + x.Then()
	}
	for _, x := range runs {
		rule := names[x.Rule]
		if x.Rule == uuid.Nil {
			rule = "Regla borrada"
		}
		vm.Runs = append(vm.Runs, vtrabajo.AutoRunRow{Run: x, Rule: rule, Href: ref.Base() + "/issues/" + strconv.Itoa(x.Issue)})
	}
	vm.CanBoards = s.boardAccess().CanEdit(ctx, actor, ref.Org.ID)

	switch vm.Form.Kind {
	case "asignar", "mover", "etiquetar", "encolar", "plazo":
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
	if vm.CanBoards && (vm.Form.Kind == "mover" || vm.Form.Kind == "archivar") {
		all, err := s.boards.svc.List(ctx, ref.Org.ID, func(uuid.UUID) bool { return false })
		if err != nil {
			return err
		}
		for _, b := range all {
			if b.Closed() || len(vm.Boards) == maxFormBoards {
				continue
			}
			item := vtrabajo.AutoBoard{Number: b.Number, Title: b.Title}
			if vm.Form.Kind == "mover" {
				fields, err := s.boards.svc.Fields(ctx, b)
				if err != nil {
					return err
				}
				for _, f := range fields {
					if f.Kind != "select" {
						continue
					}
					for _, o := range f.Options {
						item.Columns = append(item.Columns, vtrabajo.AutoColumn{Value: strconv.Itoa(b.Number) + "|" + f.ID.String() + "|" + o.ID.String(), Label: f.Name + ": " + o.Name})
					}
				}
			}
			vm.Boards = append(vm.Boards, item)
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
	s.finish(w, r, ref.Base()+"/ajustes/automatizaciones", automationErr(err), "Regla creada: jighub la aplica a partir de ahora.")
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
			msg = "Regla pausada."
		} else {
			msg = "La regla ya estaba apagada."
		}
	case "encender":
		if changed, err = s.automations.SetEnabled(ctx, c.Actor, cp, id, true); changed {
			msg = "Regla encendida a tu nombre."
		} else {
			msg = "La regla ya estaba encendida: no ha cambiado nada."
		}
	case "borrar":
		err, msg = s.automations.Delete(ctx, c.Actor, cp, id), "Regla borrada."
	default:
		s.notFound(w, r)
		return
	}
	s.finish(w, r, ref.Base()+"/ajustes/automatizaciones", automationErr(err), msg)
}

// automationErr deja que finish enseñe los errores que puede leer quien pidió la regla.
func automationErr(err error) error {
	if automations.UserError(err) {
		return errString(vbase.Capitalize(err.Error()) + ".")
	}
	return err
}
