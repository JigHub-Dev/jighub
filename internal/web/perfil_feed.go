package web

import (
	"encoding/xml"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/community"
	"jighub/internal/store"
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
	at      time.Time
	id      string
	title   string
	href    string
	summary string
	kind    string // land | estrella | proyecto | discusion | version
}

func (s *Server) profileAtom(w http.ResponseWriter, r *http.Request, handle string) {
	ctx := r.Context()
	who, err := s.userByHandle(ctx, handle)
	if err != nil || !s.canSeeProfile(ctx, nil, who) {
		s.notFound(w, r)
		return
	}
	projects, ids := s.visibleProjects(ctx, nil) // lo que ve un anónimo: proyectos públicos
	byID := make(map[uuid.UUID]store.Project, len(projects))
	for _, p := range projects {
		byID[p.ID] = p
	}
	orgs := map[uuid.UUID]store.Organization{}
	orgOf := func(id uuid.UUID) store.Organization {
		o, ok := orgs[id]
		if !ok {
			o, _ = s.q.GetOrg(ctx, id)
			orgs[id] = o
		}
		return o
	}
	ref := func(id uuid.UUID) (title, path string) {
		p := byID[id]
		o := orgOf(p.OrgID)
		return o.Slug + "/" + p.Slug, "/" + o.Slug + "/" + p.Slug
	}

	fam := []store.User{who} // un agente responde solo por sí mismo; una persona, también por sus agentes
	if who.Kind != "agent" {
		if fam, err = s.com.Family(ctx, who.ID); err != nil {
			s.fail(w, r, http.StatusInternalServerError, "No pudimos leer ese perfil", err.Error())
			return
		}
	}
	handles := community.Handles(fam)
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
		title, path := ref(wk.ProjectID)
		what := strings.TrimSpace(wk.Task)
		if what == "" {
			what = strings.TrimSpace(wk.Motive)
		}
		sum := countLabel(wk.Kept, "land sigue", "lands siguen") + " en el tronco de " + title
		if wk.Motive != "" {
			sum += ". " + wk.Motive
		}
		items = append(items, feedItem{at: wk.Last, id: s.abs(path + "/cambio/" + strconv.FormatInt(wk.LastTx, 10)), kind: "land",
			title: what + " en " + title, href: s.abs(path + "/cambio/" + strconv.FormatInt(wk.LastTx, 10)), summary: sum})
	}
	stars, _ := s.com.StarsOf(ctx, who.ID, ids, profileFeedEntries)
	for _, st := range stars {
		title, path := ref(st.ProjectID)
		items = append(items, feedItem{at: st.At, id: site + "#estrella-" + title, kind: "estrella", title: "Destacó " + title, href: s.abs(path),
			summary: who.DisplayName + " destacó el proyecto público " + title + "."})
	}
	made, _ := s.com.CreatedBy(ctx, who.ID, ids, profileFeedEntries)
	for _, mk := range made {
		title, path := ref(mk.ProjectID)
		items = append(items, feedItem{at: mk.At, id: site + "#proyecto-" + title, kind: "proyecto", title: "Creó " + title, href: s.abs(path),
			summary: who.DisplayName + " creó el proyecto público " + title + "."})
	}
	talks, err := s.com.DiscussionsBy(ctx, famIDs, ids, profileFeedEntries)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer ese perfil", err.Error())
		return
	}
	for _, d := range talks {
		title, path := ref(d.ProjectID)
		href := s.abs(path + "/discusiones/" + strconv.Itoa(d.Number))
		items = append(items, feedItem{at: d.At, id: href, kind: "discusion", title: "Abrió una discusión en " + title + ": " + d.Title, href: href,
			summary: who.DisplayName + " abrió la discusión «" + d.Title + "» en " + title + "."})
	}
	releases, err := s.com.ReleasesOfAuthor(ctx, handles, famIDs, ids, profileFeedEntries)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer ese perfil", err.Error())
		return
	}
	for _, v := range releases {
		title, path := ref(v.ProjectID)
		href := s.abs(path + "/versiones/" + v.Tag)
		items = append(items, feedItem{at: v.At, id: href, kind: "version", title: "Versión " + v.Tag + " de " + title, href: href,
			summary: "Se publicó la versión " + v.Tag + " de " + title + ": " + v.Title + "."})
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].at.After(items[j].at) })
	if len(items) > profileFeedEntries {
		items = items[:profileFeedEntries]
	}

	newest := who.CreatedAt.Time
	if len(items) > 0 {
		newest = items[0].at
	}
	feed := atomFeed{
		Lang: "es", ID: site, Title: "Actividad pública de " + who.DisplayName + " (@" + who.Handle + ") en jighub",
		Subtitle: "Lands que siguen en el tronco, proyectos destacados y creados, discusiones abiertas y versiones publicadas, solo de proyectos públicos.",
		Links:    []atomLink{{Rel: "self", Type: "application/atom+xml", Href: site + ".atom"}, {Rel: "alternate", Type: "text/html", Href: site}},
		Updated:  atomTime(newest),
	}
	for _, it := range items {
		feed.Entries = append(feed.Entries, atomEntry{
			ID: it.id, Title: it.title, Updated: atomTime(it.at), Published: atomTime(it.at),
			Author: atomName{Name: who.DisplayName}, Link: atomLink{Rel: "alternate", Type: "text/html", Href: it.href},
			Category: &atomCat{Term: it.kind}, Summary: it.summary, Content: atomText{Type: "text", Body: it.summary},
		})
	}

	h := w.Header()
	h.Set("Content-Type", "application/atom+xml; charset=utf-8")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "public, max-age=300")
	h.Set("Last-Modified", newest.UTC().Format(http.TimeFormat))
	if ims := r.Header.Get("If-Modified-Since"); ims != "" {
		if t, err := http.ParseTime(ims); err == nil && !newest.UTC().Truncate(time.Second).After(t) {
			w.WriteHeader(http.StatusNotModified)
			return
		}
	}
	_, _ = w.Write([]byte(xml.Header))
	enc := xml.NewEncoder(w)
	enc.Indent("", "  ")
	_ = enc.Encode(feed)
}
