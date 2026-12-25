package web

import (
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/community"
	"jighub/internal/config"
	"jighub/internal/gallery"
	"jighub/internal/issues"
	"jighub/internal/store"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcomunidad"
)

const (
	galleryPageSize = 24
	galleryTopics   = 12
	gallerySearch   = 5 // personas y organizaciones que acompañan a los proyectos al buscar
)

// galleryScope dice qué proyectos entran en la galería de quien mira: nil, los públicos (la nube, o cualquiera sin cuenta); en una instalación de empresa, lo que la persona puede ver.
func (s *Server) galleryScope(r *http.Request, u *store.User) []uuid.UUID {
	if u == nil || s.cfg.Mode == config.ModeCloud {
		return nil
	}
	ps, _ := s.visibleProjects(r.Context(), u)
	ids := make([]uuid.UUID, len(ps)) // nunca nil: sin nada que ver, no sale nada
	for i, p := range ps {
		ids[i] = p.ID
	}
	return ids
}

// home es `/`: descubrir proyectos.
func (s *Server) home(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u, logged := s.currentUser(r)
	up := &u
	if !logged {
		up = nil
		if open, _ := s.auth.SetupOpen(ctx); open {
			s.toLogin(w, r)
			return
		}
		// En la nube, quien llega sin sesión ve la portada. La galería sigue en /?orden=…, ?tema=… y ?q=….
		if q := r.URL.Query(); s.cfg.Mode == config.ModeCloud && !q.Has("orden") && !q.Has("tema") && !q.Has("q") && !q.Has("pagina") {
			s.landing(w, r)
			return
		}
	}
	fail := func(err error) {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer los proyectos", err.Error())
	}
	only := s.galleryScope(r, up)
	var err error
	q := r.URL.Query()
	vm := vcomunidad.GalleryVM{Text: strings.TrimSpace(q.Get("q")), Topic: community.CleanFilter(q.Get("tema")), Sort: community.SortMoving, Visitor: !logged}
	if o := q.Get("orden"); o == community.SortNew || o == community.SortWeek {
		vm.Sort = o
	}
	filters, filtered := community.ReadExploreText(vm.Text)
	textMax := 80
	if filtered {
		textMax = 200 // con filtros hace falta más sitio
	}
	if t := []rune(vm.Text); len(t) > textMax {
		vm.Text = string(t[:textMax])
		filters, filtered = community.ReadExploreText(vm.Text)
	}
	page, _ := strconv.Atoi(q.Get("pagina"))
	page = min(max(page, 1), 1000)
	gq := community.GalleryQuery{Only: only, Sort: vm.Sort, Topic: vm.Topic, Limit: galleryPageSize, Offset: (page - 1) * galleryPageSize}
	if vm.Text != "" { // buscar mira todo: ni tema ni orden
		gq = community.GalleryQuery{Only: only, Text: vm.Text, Limit: galleryPageSize, Offset: gq.Offset}
	}
	if filtered {
		if up != nil {
			root := community.Root(*up)
			filters.Viewer = &root
		}
		ids, err := s.com.FilterIDs(ctx, only, filters)
		if err != nil {
			fail(err)
			return
		}
		gq = community.GalleryQuery{Only: ids, Text: filters.Text, Sort: filters.Sort, Limit: galleryPageSize, Offset: gq.Offset}
		if gq.Sort == community.SortWeek && gq.Text != "" { // «semana» no mira texto
			gq.Sort = ""
		}
	}
	gq.NoArchived = vm.Text == "" && vm.Topic == "" // el inicio; buscar y los temas sí los enseñan
	if vm.Cards, vm.Total, err = s.com.Gallery(ctx, gq); err != nil {
		fail(err)
		return
	}
	s.markHelpWantedGallery(ctx, up, vm.Cards)
	vm.Covers = make([]string, len(vm.Cards))
	for i, c := range vm.Cards {
		vm.Covers[i] = gallery.ImageSrc("/"+c.Org+"/"+c.Slug, c.CoverVersion, c.Image, s.img.URL)
	}
	// Sin cuenta y sin nada público no hay nada que enseñar: a entrar.
	if !logged && vm.Total == 0 && vm.Text == "" && vm.Topic == "" && page == 1 {
		s.toLogin(w, r)
		return
	}
	if vm.Text == "" {
		if vm.Topics, err = s.com.GalleryTopics(ctx, only, galleryTopics); err != nil {
			fail(err)
			return
		}
		if vm.Topic != "" && up != nil {
			followed, err := s.com.FollowedTopics(ctx, up.ID)
			if err != nil {
				fail(err)
				return
			}
			vm.FollowsTopic = slices.Contains(followed, vm.Topic)
			// Lo escrito en la dirección puede no valer como tema: entonces no se ofrece seguirlo.
			ts, err := community.NormalizeTopics(vm.Topic)
			vm.CanFollowTopic = vm.FollowsTopic || err == nil && len(ts) == 1
		}
		if vm.Topic != "" && !slices.Contains(vm.Topics, vm.Topic) {
			vm.Topics = append(vm.Topics, vm.Topic)
		}
	} else if !filtered { // un filtro es de proyectos: personas y organizaciones no lo cumplen
		people, _ := s.com.SearchPeople(ctx, vm.Text, gallerySearch, false)
		for _, p := range people {
			vm.People = append(vm.People, personRef(p.Handle, p.DisplayName, p.Kind))
		}
		orgs, _ := s.com.SearchOrgs(ctx, vm.Text, gallerySearch)
		for _, o := range orgs {
			vm.Orgs = append(vm.Orgs, vbase.PersonRef{Handle: o.Slug, DisplayName: o.Name, Kind: "org", Href: "/" + o.Slug})
		}
	}
	link := func(p int) string {
		if vm.Text != "" {
			return "/?" + url.Values{"q": {vm.Text}, "pagina": {strconv.Itoa(p)}}.Encode()
		}
		href := vcomunidad.GalleryHref(vm.Topic, vm.Sort, p)
		if href == "/" && !logged && s.cfg.Mode == config.ModeCloud {
			return vbase.GalleryAll // «/» es la portada: la primera página de la galería es otra dirección
		}
		return href
	}
	switch {
	case page > 1 && len(vm.Cards) == 0:
		vm.First = link(1)
	case page > 1:
		vm.Prev = link(page - 1)
	}
	if page*galleryPageSize < vm.Total {
		vm.Next = link(page + 1)
	}
	if logged {
		invited, err := s.myInvites(ctx, u.ID)
		if err != nil {
			fail(err)
			return
		}
		vm.Invited = len(invited)
	}
	vm.All = vcomunidad.GalleryHref("", vm.Sort, 1)
	if !logged && s.cfg.Mode == config.ModeCloud && vm.All == "/" {
		vm.All = vbase.GalleryAll // «/» es la portada
	}
	vm.Page = s.liteUser(w, r, up, "inicio", "Inicio")
	vm.Page.Visitante = !logged
	vm.Saved = s.savedViewsBar(r, up, issues.ViewProjects, vm.Text)
	if vm.Saved.Kind != "" {
		if kind, text := s.takeFlash(w, r); text != "" {
			vm.Page.Flash, vm.Page.FlashKind = text, kind
		}
	}
	// La canónica de una búsqueda es la lista entera; en la nube «/» sin cuenta es la portada y no la galería.
	canon := vcomunidad.GalleryHref(vm.Topic, vm.Sort, page)
	switch {
	case vm.Text != "":
		canon = vm.All
	case canon == "/" && r.URL.RawQuery != "" && !logged && s.cfg.Mode == config.ModeCloud:
		canon = vbase.GalleryAll
	}
	vm.Meta = s.metaSite(up, "Proyectos en jighub", "Descubre proyectos alojados en jighub, por nombre o por tema.", canon, vm.Text != "")
	if vm.Topic != "" && vm.Text == "" {
		vm.Meta = s.metaTopic(up, vm.Topic, vm.Total, canon)
	}
	s.render(w, r, http.StatusOK, vcomunidad.GalleryPage(vm))
}
