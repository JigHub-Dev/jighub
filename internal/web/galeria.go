package web

import (
	"context"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/community"
	"jighub/internal/config"
	"jighub/internal/db"
	"jighub/internal/gallery"
	"jighub/internal/idioma"
	"jighub/internal/issues"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcomunidad"
)

const (
	galleryPageSize = 24
	galleryTopics   = 12
	gallerySearch   = 5 // personas y organizaciones que acompañan a los proyectos al buscar
)

// galleryScope dice qué proyectos entran en la galería de quien mira: nil, los públicos (la nube, o cualquiera sin cuenta); en una instalación de empresa, lo que la persona puede ver.
func (s *Server) galleryScope(r *http.Request, u *store.User) ([]uuid.UUID, error) {
	if u == nil || s.cfg.Mode == config.ModeCloud {
		return nil, nil
	}
	ps, _, err := s.readableProjects(r.Context(), u)
	if err != nil {
		return nil, err // sin la lista, la galería saldría como si no hubiera proyectos
	}
	ids := make([]uuid.UUID, len(ps)) // nunca nil: sin nada que ver, no sale nada
	for i, p := range ps {
		ids[i] = p.ID
	}
	return ids, nil
}

// home es `/`: con sesión, Inicio; buscando, por tema u orden, y sin sesión, descubrir proyectos.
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
	if q := r.URL.Query(); logged && !q.Has("orden") && !q.Has("tema") && !q.Has("q") && !q.Has("pagina") {
		s.needUser(s.resumeReturn(s.inicioPage))(w, r)
		return
	}
	fail := func(err error) {
		s.fail(w, r, http.StatusInternalServerError, textos.ComunidadGenteGaleriaFallo.T(ctx), idioma.Mensaje(ctx, err))
	}
	only, err := s.galleryScope(r, up)
	if err != nil {
		fail(err)
		return
	}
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
	// Las lecturas van juntas (db.Juntas): las de una misma función son seguidas.
	var followed []string
	var invited []vbase.NamedInvite
	var saved vbase.SavedSearchesVM
	read := []func(context.Context) error{
		func(ctx context.Context) (err error) {
			if vm.Cards, vm.Total, err = s.com.Gallery(ctx, gq); err == nil {
				s.markHelpWantedGallery(ctx, up, vm.Cards)
			}
			return err
		},
		func(ctx context.Context) error {
			saved = s.savedViewsBar(r.WithContext(ctx), up, issues.ViewProjects, vm.Text)
			return nil
		},
	}
	if logged {
		read = append(read, func(ctx context.Context) (err error) { invited, err = s.myInvites(ctx, u.ID); return err })
	}
	switch {
	case vm.Text == "":
		read = append(read, func(ctx context.Context) (err error) {
			vm.Topics, err = s.com.GalleryTopics(ctx, only, galleryTopics)
			return err
		})
		if vm.Topic != "" && up != nil {
			read = append(read, func(ctx context.Context) (err error) { followed, err = s.com.FollowedTopics(ctx, up.ID); return err })
		}
	case !filtered: // un filtro es de proyectos: personas y organizaciones no lo cumplen
		read = append(read,
			func(ctx context.Context) error {
				people, _ := s.com.SearchPeople(ctx, vm.Text, gallerySearch, false)
				for _, p := range people {
					vm.People = append(vm.People, personRef(p.Handle, p.DisplayName, p.Kind))
				}
				return nil
			},
			func(ctx context.Context) error {
				orgs, _ := s.com.SearchOrgs(ctx, vm.Text, gallerySearch)
				for _, o := range orgs {
					vm.Orgs = append(vm.Orgs, vbase.PersonRef{Handle: o.Slug, DisplayName: o.Name, Kind: "org", Href: "/" + o.Slug})
				}
				return nil
			})
	}
	if err = db.Juntas(ctx, read...); err != nil {
		fail(err)
		return
	}
	vm.Covers = make([]string, len(vm.Cards))
	for i, c := range vm.Cards {
		vm.Covers[i] = gallery.ImageSrc("/"+c.Org+"/"+c.Slug, c.CoverVersion, c.Image, s.img.URL)
	}
	// Sin cuenta y sin nada público no hay nada que enseñar: a entrar. «Esta semana» vacía no dice que no haya nada: enseña su aviso.
	if !logged && vm.Total == 0 && vm.Text == "" && vm.Topic == "" && vm.Sort != community.SortWeek && page == 1 {
		s.toLogin(w, r)
		return
	}
	if vm.Text == "" && vm.Topic != "" {
		if up != nil {
			vm.FollowsTopic = slices.Contains(followed, vm.Topic)
			// Lo escrito en la dirección puede no valer como tema: entonces no se ofrece seguirlo.
			ts, err := community.NormalizeTopics(vm.Topic)
			vm.CanFollowTopic = vm.FollowsTopic || err == nil && len(ts) == 1
		}
		if !slices.Contains(vm.Topics, vm.Topic) {
			vm.Topics = append(vm.Topics, vm.Topic)
		}
	}
	link := func(p int) string {
		if vm.Text != "" {
			return "/?" + url.Values{"q": {vm.Text}, "pagina": {strconv.Itoa(p)}}.Encode()
		}
		href := vcomunidad.GalleryHref(vm.Topic, vm.Sort, p)
		if href == "/" && (logged || s.cfg.Mode == config.ModeCloud) {
			return vbase.GalleryAll // «/» es Inicio o la portada: la primera página de la galería es otra dirección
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
	vm.Invited = len(invited)
	vm.All = vcomunidad.GalleryHref("", vm.Sort, 1)
	if (logged || s.cfg.Mode == config.ModeCloud) && vm.All == "/" {
		vm.All = vbase.GalleryAll // «/» es Inicio o la portada
	}
	vm.Page = s.liteUser(w, r, up, "proyectos", textos.ComunProyectos.T(ctx))
	vm.Page.Visitante = !logged
	vm.Saved = saved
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
	vm.Meta = s.metaSite(ctx, up, textos.ComunidadGenteProyectosEnJighub.T(ctx), textos.ComunidadGenteGaleriaMeta.T(ctx), canon, vm.Text != "")
	if vm.Topic != "" && vm.Text == "" {
		vm.Meta = s.metaTopic(up, vm.Topic, vm.Total, canon)
	}
	s.render(w, r, http.StatusOK, vcomunidad.GalleryPage(vm))
}
