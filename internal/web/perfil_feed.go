package web

import (
	"log/slog"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// Feed Atom de la actividad pública de una cuenta: /u/{handle}.atom (docs/COMUNIDAD-WEB.md, «Perfil completo»).
//
// Solo hechos públicos: lands que siguen en el tronco de proyectos públicos, proyectos públicos que destacó o creó, discusiones que abrió
// (sin las ocultas) y versiones publicadas en los proyectos públicos donde es autora.
// Nunca depende de quién pide: sin cookie ni token, y un perfil que no ve cualquiera (oculto, desactivado, agente sin perfil público) da el
// mismo 404 que el perfil. El mux de Go no admite `{handle}.atom` (el comodín ocupa un segmento entero), así que `GET /u/{handle}` lo
// reparte aquí según el sufijo; un usuario no puede llamarse «x.atom» (los handles no llevan punto).

const (
	profileFeedDays    = 90
	profileFeedEntries = 30
)

// profileOrFeed atiende /u/{handle}: el perfil, o el feed si el segmento termina en .atom.
func (s *Server) profileOrFeed(w http.ResponseWriter, r *http.Request) {
	if h := r.PathValue("handle"); strings.HasSuffix(h, ".atom") {
		s.profileAtom(w, r, strings.TrimSuffix(h, ".atom"))
		return
	}
	s.profile(w, r)
}

type feedItem struct {
	At      time.Time `json:"-"`
	Id      string    `json:"-"`
	Title   string    `json:"-"`
	Href    string    `json:"-"`
	summary string
	kind    string // land | estrella | proyecto | discusion | version
}

func (s *Server) profileAtom(w http.ResponseWriter, r *http.Request, handle string) {
	ctx := r.Context()
	if !s.anonFeeds(w, r) {
		return
	}
	who, err := s.userByHandle(ctx, handle)
	if err != nil || !s.canSeeProfile(ctx, nil, who) {
		s.notFound(w, r)
		return
	}
	projects, ids, err := s.readableProjects(ctx, nil) // lo que ve un anónimo: proyectos públicos
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.ComunidadGentePerfilNoLeido.T(ctx), idioma.Mensaje(ctx, err))
		return
	}
	byID := make(map[uuid.UUID]store.Project, len(projects))
	for _, p := range projects {
		byID[p.ID] = p
	}
	orgs := map[uuid.UUID]store.Organization{}
	// Sin la organización no hay título ni dirección: esa entrada se omite.
	ref := func(id uuid.UUID) (title, path string, ok bool) {
		p := byID[id]
		o, ok := orgs[p.OrgID]
		if !ok {
			var err error
			if o, err = s.q.GetOrg(ctx, p.OrgID); err != nil {
				slog.WarnContext(ctx, "no se pudo leer la organización para el feed del perfil", "proyecto", p.Slug, "error", err)
				return "", "", false
			}
			orgs[p.OrgID] = o
		}
		return o.Slug + "/" + p.Slug, "/" + o.Slug + "/" + p.Slug, true
	}

	fam := []store.User{who} // un agente responde solo por sí mismo; una persona, también por sus agentes
	if who.Kind != "agent" {
		if fam, err = s.com.Family(ctx, who.ID); err != nil {
			s.fail(w, r, http.StatusInternalServerError, textos.ComunidadGentePerfilNoLeido.T(ctx), idioma.Mensaje(ctx, err))
			return
		}
	}
	handles := s.com.JigNames(ctx, fam)
	famIDs := make([]uuid.UUID, len(fam))
	for i, u := range fam {
		famIDs[i] = u.ID
	}
	site := s.abs("/u/" + who.Handle)
	var items []feedItem

	work, _ := s.com.Recent(ctx, handles, ids, profileFeedDays, profileFeedEntries)
	s.titleWork(ctx, work)
	for _, wk := range work {
		if wk.Kept == 0 {
			continue // todo revertido: no sigue en el tronco
		}
		title, path, ok := ref(wk.ProjectID)
		if !ok {
			continue
		}
		what := strings.TrimSpace(wk.Task)
		if what == "" {
			what = strings.TrimSpace(wk.Motive)
		}
		sum := textos.ComunidadGenteFeedEnTronco.T(ctx, textos.ComunidadGenteFeedLands.T(ctx, wk.Kept), title)
		if wk.Motive != "" {
			sum += ". " + wk.Motive
		}
		items = append(items, feedItem{At: wk.Last, Id: s.abs(path + "/cambio/" + strconv.FormatInt(wk.LastTx, 10)), kind: "land",
			Title: textos.ComunidadGenteFeedTrabajoEn.T(ctx, what, title), Href: s.abs(workHref(path, wk.Task, wk.LastTx)), summary: sum})
	}
	stars, _ := s.com.StarsOf(ctx, who.ID, ids, profileFeedEntries)
	for _, st := range stars {
		title, path, ok := ref(st.ProjectID)
		if !ok {
			continue
		}
		items = append(items, feedItem{At: st.At, Id: site + "#estrella-" + title, kind: "estrella", Title: textos.ComunidadGenteFeedDestaco.T(ctx, title), Href: s.abs(path),
			summary: textos.ComunidadGenteFeedDestacoResumen.T(ctx, who.DisplayName, title)})
	}
	made, _ := s.com.CreatedBy(ctx, who.ID, ids, profileFeedEntries)
	for _, mk := range made {
		title, path, ok := ref(mk.ProjectID)
		if !ok {
			continue
		}
		items = append(items, feedItem{At: mk.At, Id: site + "#proyecto-" + title, kind: "proyecto", Title: textos.ComunidadGenteFeedCreo.T(ctx, title), Href: s.abs(path),
			summary: textos.ComunidadGenteFeedCreoResumen.T(ctx, who.DisplayName, title)})
	}
	talks, err := s.com.DiscussionsBy(ctx, famIDs, ids, profileFeedEntries)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.ComunidadGentePerfilNoLeido.T(ctx), idioma.Mensaje(ctx, err))
		return
	}
	for _, d := range talks {
		title, path, ok := ref(d.ProjectID)
		if !ok {
			continue
		}
		href := s.abs(path + "/discusiones/" + strconv.Itoa(d.Number))
		items = append(items, feedItem{At: d.At, Id: href, kind: "discusion", Title: textos.ComunidadGenteFeedAbrioDiscusion.T(ctx, title, d.Title), Href: href,
			summary: textos.ComunidadGenteFeedAbrioResumen.T(ctx, who.DisplayName, d.Title, title)})
	}
	releases, err := s.com.ReleasesOfAuthor(ctx, handles, famIDs, ids, profileFeedEntries)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.ComunidadGentePerfilNoLeido.T(ctx), idioma.Mensaje(ctx, err))
		return
	}
	for _, v := range releases {
		title, path, ok := ref(v.ProjectID)
		if !ok {
			continue
		}
		href := s.abs(path + "/versiones/" + v.Tag)
		items = append(items, feedItem{At: v.At, Id: href, kind: "version", Title: textos.ComunidadGenteFeedVersion.T(ctx, v.Tag, title), Href: href,
			summary: textos.ComunidadGenteFeedVersionResumen.T(ctx, v.Tag, title, v.Title)})
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].At.After(items[j].At) })
	if len(items) > profileFeedEntries {
		items = items[:profileFeedEntries]
	}

	newest := who.CreatedAt.Time
	if len(items) > 0 {
		newest = items[0].At
	}
	feed := atomFeed{
		Lang: string(idioma.Actual(ctx)), ID: site, Title: textos.ComunidadGenteFeedPerfilTitulo.T(ctx, who.DisplayName, who.Handle),
		Subtitle: textos.ComunidadGenteFeedPerfilSubtitulo.T(ctx),
		Links:    []atomLink{{Rel: "self", Type: "application/atom+xml", Href: site + ".atom"}, {Rel: "alternate", Type: "text/html", Href: site}},
	}
	for _, it := range items {
		feed.Entries = append(feed.Entries, atomEntry{
			ID: it.Id, Title: it.Title, Updated: atomTime(it.At), Published: atomTime(it.At),
			Author: atomName{Name: who.DisplayName}, Link: atomLink{Rel: "alternate", Type: "text/html", Href: it.Href},
			Category: &atomCat{Term: it.kind}, Summary: it.summary, Content: atomText{Type: "text", Body: it.summary},
		})
	}

	writeAtom(w, r, feed, newest, false)
}
