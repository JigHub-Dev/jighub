package web

// «Para empezar» (/para-empezar, docs/COMUNIDAD-WEB.md): issues abiertas de proyectos públicos con una de
// las dos etiquetas de entrada, para personas o para agentes, filtrables por lenguaje.

import (
	"net/http"
	"strconv"

	"github.com/google/uuid"

	"jighub/internal/community"
	"jighub/internal/idioma"
	"jighub/internal/labels"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/ui"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcomunidad"
)

// startersPageSize es cuántas issues entran en una página.
const startersPageSize = 30

func (s *Server) exploreStarters(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u, logged := s.currentUser(r)
	var up *store.User
	if logged {
		up = &u
	}
	q := r.URL.Query()
	vm := vcomunidad.StartersVM{ForAgents: q.Get("para") == "agentes", Label: labels.FirstChange, Language: community.CleanFilter(q.Get("lenguaje"))}
	if vm.ForAgents {
		vm.Label = labels.AgentReady
	}
	vm.Page = s.liteUser(w, r, up, "inicio", textos.ComunidadPortalEmpezarTitulo.T(ctx), vbase.Crumb{Label: textos.ComunidadPortalEmpezarTitulo.T(ctx)})
	pageN, _ := strconv.Atoi(q.Get("pagina"))
	pageN = min(max(pageN, 1), 1000)
	sq := community.StarterQuery{Label: vm.Label, Language: vm.Language, Limit: startersPageSize, Offset: (pageN - 1) * startersPageSize}
	if up != nil {
		root := community.Root(*up)
		sq.Viewer = &root
		vm.Everywhere = q.Get("donde") == "todo"
		if vm.Everywhere {
			visible, err := s.authz.VisibleProjects(ctx, actorOf(up))
			if err != nil {
				s.fail(w, r, http.StatusInternalServerError, textos.ComunidadPortalEmpezarNoProyectos.T(ctx), idioma.Mensaje(ctx, err))
				return
			}
			for _, p := range visible {
				sq.Readable = append(sq.Readable, p.ID)
			}
		}
	}
	if name := q.Get("organizacion"); name != "" {
		org, err := s.q.GetOrgBySlug(ctx, name)
		if err != nil || !s.orgShown(ctx, org, up) {
			s.notFound(w, r)
			return
		}
		vm.Org, vm.OrgName = org.Slug, org.Name
		sq.Among = []uuid.UUID{} // vacía y no nil: nil no filtraría
		visible, _, err := s.readableProjects(ctx, up)
		if err != nil {
			s.fail(w, r, http.StatusInternalServerError, textos.ComunidadPortalEmpezarNoIssues.T(ctx), idioma.Mensaje(ctx, err))
			return
		}
		for _, p := range visible {
			if p.OrgID == org.ID {
				sq.Among = append(sq.Among, p.ID)
			}
		}
	}
	href := func(agents bool, lang string, page int) string {
		return vcomunidad.StartersScoped(vcomunidad.InOrg(vcomunidad.StartersHref(agents, lang, page), vm.Org), vm.Everywhere)
	}
	res, err := s.com.Starters(ctx, sq)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.ComunidadPortalEmpezarNoIssues.T(ctx), idioma.Mensaje(ctx, err))
		return
	}
	vm.Total = res.Total
	for _, it := range res.Items {
		base := "/" + it.OrgSlug + "/" + it.ProjectSlug
		row := vcomunidad.StarterRowVM{Project: ui.FullName(it.OrgSlug, it.ProjectSlug), ProjectHref: base, Title: it.Title,
			Href: base + "/issues/" + strconv.Itoa(int(it.Number)), Ref: "#" + strconv.Itoa(int(it.Number)), At: it.CreatedAt, Comments: it.Comments}
		for _, l := range it.Labels {
			row.Labels = append(row.Labels, ui.LabelProps{Name: l.Name, Color: l.Color})
		}
		vm.Rows = append(vm.Rows, row)
	}
	seen := false
	for _, o := range res.Languages {
		on := o.Value == vm.Language
		seen = seen || on
		next := o.Value
		if on {
			next = ""
		}
		vm.Languages = append(vm.Languages, vcomunidad.FilterChip{Label: o.Value, N: idioma.Numero(ctx, o.N), On: on, Href: href(vm.ForAgents, next, 1)})
	}
	if vm.Language != "" && !seen { // un lenguaje de la URL que no está en la lista: sigue visible y se puede quitar
		vm.Languages = append([]vcomunidad.FilterChip{{Label: vm.Language, On: true, Href: href(vm.ForAgents, "", 1)}}, vm.Languages...)
	}
	vm.ClearHref = href(vm.ForAgents, "", 1)
	if up != nil {
		vm.ScopeHref = vcomunidad.StartersScoped(vcomunidad.InOrg(vcomunidad.StartersHref(vm.ForAgents, vm.Language, 1), vm.Org), !vm.Everywhere)
	}
	if len(vm.Rows) == 0 && res.Total > 0 {
		vm.FirstHref = href(vm.ForAgents, vm.Language, 1)
	}
	if pageN > 1 {
		vm.Prev = href(vm.ForAgents, vm.Language, pageN-1)
	}
	if pageN*startersPageSize < res.Total {
		vm.Next = href(vm.ForAgents, vm.Language, pageN+1)
	}
	canonPage := pageN
	if vm.Language != "" { // la canónica quita el lenguaje: la página N de lo filtrado no es la N de la lista entera
		canonPage = 1
	}
	vm.Meta = s.metaSite(ctx, up, textos.ComunidadPortalEmpezarMetaTitulo.T(ctx),
		textos.ComunidadPortalEmpezarMetaDetalle.T(ctx),
		vcomunidad.InOrg(vcomunidad.StartersHref(vm.ForAgents, "", canonPage), vm.Org), vm.Language != "" || vm.FirstHref != "" || vm.Everywhere)
	s.render(w, r, http.StatusOK, vcomunidad.StartersPage(vm))
}
