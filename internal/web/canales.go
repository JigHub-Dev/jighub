package web

// Canales Atom de la cara pública (docs/COMUNIDAD-WEB.md, «Feeds»): las discusiones de un proyecto (y las de una categoría) y,
// de una organización, sus anuncios y su actividad. Más la puerta de todos los canales sin cuenta: traen solo lo que ve quien
// no tiene sesión y, en una instalación sin visitas sin cuenta, no existen. No se guarda nada: cada petición lee de nuevo.

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/idioma"
	"jighub/internal/md"
	"jighub/internal/politica"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

// orgActivityDays es hasta dónde mira el canal de actividad de una organización.
const orgActivityDays = 90

// feedsOn dice si la instalación admite canales sin cuenta: ni en modo privado ni con un tope de visibilidad.
func (s *Server) feedsOn(ctx context.Context) (bool, error) {
	private, err := politica.PrivateMode(ctx, s.q)
	if err != nil || private {
		return false, err
	}
	most, err := politica.MaxVisibility(ctx, s.q)
	return err == nil && most == politica.Public, err
}

// announceFeeds dice si las páginas enlazan los canales; en duda, no.
func (s *Server) announceFeeds(ctx context.Context) bool {
	on, err := s.feedsOn(ctx)
	return err == nil && on
}

// anonFeeds es la puerta de la instalación; si no hay canales ya contestó.
func (s *Server) anonFeeds(w http.ResponseWriter, r *http.Request) bool {
	on, err := s.feedsOn(r.Context())
	if err != nil {
		s.logErr(r, err)
		http.Error(w, textos.ProyectoVariosNoComprobarInstalacion.T(r.Context()), http.StatusServiceUnavailable)
		return false
	}
	if !on {
		s.notFound(w, r)
	}
	return on
}

// anonFeed es la puerta del canal de un proyecto: que la instalación tenga canales y que cualquiera vea el proyecto, aunque
// quien pide tenga sesión (en cuarentena, en duda o cerrado no hay canal). Si no, ya contestó.
func (s *Server) anonFeed(w http.ResponseWriter, r *http.Request, p store.Project) bool {
	if !s.anonFeeds(w, r) {
		return false
	}
	if p.Visibility != authz.VisPublic || !s.canView(r.Context(), p, nil) {
		s.notFound(w, r)
		return false
	}
	return true
}

// postEntries son las entradas de unas discusiones. base da la dirección completa de cada proyecto. De un texto oculto o
// borrado no sale nada.
func (s *Server) postEntries(ctx context.Context, posts []community.FeedPost, base func(uuid.UUID) string) ([]atomEntry, error) {
	keys := map[uuid.UUID][]string{}
	for _, p := range posts {
		keys[p.ProjectID] = append(keys[p.ProjectID], strconv.Itoa(int(p.Number)))
	}
	texts := map[string]string{}
	for project, k := range keys {
		descs, err := s.q.DiscussionDescriptions(ctx, store.DiscussionDescriptionsParams{ProjectID: project, Keys: k})
		if err != nil {
			return nil, err
		}
		for _, d := range descs {
			texts[project.String()+"/"+d.SubjectKey] = d.Body
		}
	}
	var out []atomEntry
	for _, p := range posts {
		n := strconv.Itoa(int(p.Number))
		href := base(p.ProjectID) + "/discusiones/" + n
		raw := texts[p.ProjectID.String()+"/"+n]
		html, err := md.Render(ctx, []byte(raw))
		if (err != nil && !errors.Is(err, md.ErrBusy)) || md.Waiting(html) { // un lector guarda lo que recibe: solo el resumen
			html = ""
		}
		summary := md.Excerpt(raw, 280)
		if summary == "" {
			summary = textos.ProyectoVariosDiscusionEn.T(ctx, n, p.Category)
		}
		out = append(out, atomEntry{
			ID: href, Title: p.Title, Updated: atomTime(p.LastActivityAt), Published: atomTime(p.CreatedAt), Author: atomName{Name: p.Author},
			Link: atomLink{Rel: "alternate", Type: "text/html", Href: href}, Category: &atomCat{Term: p.Category},
			Summary: summary, Content: atomText{Type: "html", Body: html},
		})
	}
	return out, nil
}

// newestPost es la última actividad de unas discusiones, o since si no hay ninguna posterior.
func newestPost(posts []community.FeedPost, since time.Time) time.Time {
	for _, p := range posts {
		if p.LastActivityAt.After(since) {
			since = p.LastActivityAt
		}
	}
	return since
}

// discussionsAtom es el canal de las discusiones nuevas de un proyecto público; con `?categoria=`, las de una. Un proyecto que
// no ve cualquiera, uno sin discusiones encendidas o una discusión oculta no dejan rastro.
func (s *Server) discussionsAtom(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, _ *store.User) {
	if !ref.Project.DiscussionsOn {
		s.notFound(w, r)
		return
	}
	if !s.anonFeed(w, r, ref.Project) {
		return
	}
	ctx := r.Context()
	fail := func(err error) {
		s.logErr(r, err)
		s.fail(w, r, http.StatusInternalServerError, textos.ProyectoVariosNoLeerDiscusiones.T(r.Context()), err.Error())
	}
	base := s.abs(ref.Base())
	slug := ref.Org.Slug + "/" + ref.Project.Slug
	id, self, title := base+"/discusiones", base+"/discusiones.atom", textos.ProyectoVariosDiscusionesDe.T(ctx, slug)
	category := r.URL.Query().Get("categoria")
	if category != "" {
		cat, err := s.q.GetDiscussionCategory(ctx, store.GetDiscussionCategoryParams{ProjectID: ref.Project.ID, Slug: category})
		if errors.Is(err, pgx.ErrNoRows) {
			s.notFound(w, r)
			return
		}
		if err != nil {
			fail(err)
			return
		}
		query := "?categoria=" + url.QueryEscape(cat.Slug)
		id, self, title = id+query, self+query, textos.ProyectoVariosDiscusionesDe.T(ctx, slug)+": "+cat.Name
	}
	posts, err := s.com.FeedPosts(ctx, []uuid.UUID{ref.Project.ID}, category, false, atomEntries)
	if err != nil {
		fail(err)
		return
	}
	entries, err := s.postEntries(ctx, posts, func(uuid.UUID) string { return base })
	if err != nil {
		fail(err)
		return
	}
	writeAtom(w, r, atomFeed{
		Lang: string(idioma.Actual(ctx)), ID: id, Title: title, Subtitle: textos.ProyectoVariosDiscusionesSubtitulo.T(ctx),
		Links:   []atomLink{{Rel: "self", Type: "application/atom+xml", Href: self}, {Rel: "alternate", Type: "text/html", Href: id}},
		Entries: entries,
	}, newestPost(posts, ref.Project.CreatedAt.Time), false)
}

// orgFeedTarget es la organización de `/orgs/{org}/….atom` si la ve cualquiera, con los proyectos suyos que ve cualquiera.
// Siempre es la vista de quien no ha entrado. Si no hay canal, ya contestó.
func (s *Server) orgFeedTarget(w http.ResponseWriter, r *http.Request) (store.Organization, map[uuid.UUID]store.Project, []uuid.UUID, bool) {
	ctx := r.Context()
	if !s.anonFeeds(w, r) {
		return store.Organization{}, nil, nil, false
	}
	org, err := s.q.GetOrgBySlug(ctx, r.PathValue("org"))
	if err != nil || !s.orgShown(ctx, org, nil) {
		s.notFound(w, r)
		return store.Organization{}, nil, nil, false
	}
	projects, err := s.visibleProjectsOfOrg(ctx, nil, org.ID)
	if err != nil { // un canal vacío haría que los lectores dieran por borradas las entradas
		s.logErr(r, err)
		s.fail(w, r, http.StatusServiceUnavailable, textos.ProyectoVariosNoLeerProyectos.T(r.Context()), textos.ProyectoVariosEnUnosMinutos.T(r.Context()))
		return store.Organization{}, nil, nil, false
	}
	byID := map[uuid.UUID]store.Project{}
	var ids []uuid.UUID
	for _, p := range projects {
		if p.Visibility == authz.VisPublic && !p.RestoreClosedAt.Valid {
			byID[p.ID] = p
			ids = append(ids, p.ID)
		}
	}
	return org, byID, ids, true
}

// orgAnnouncementsAtom es GET /orgs/{org}/anuncios.atom: los anuncios del proyecto del que salen las discusiones de la
// organización, si lo ve cualquiera.
func (s *Server) orgAnnouncementsAtom(w http.ResponseWriter, r *http.Request) {
	org, byID, _, ok := s.orgFeedTarget(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	fail := func(err error) {
		s.logErr(r, err)
		s.fail(w, r, http.StatusInternalServerError, textos.ProyectoVariosNoLeerAnuncios.T(r.Context()), err.Error())
	}
	row, err := s.q.GetOrgDiscussions(ctx, org.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		s.notFound(w, r)
		return
	}
	if err != nil {
		fail(err)
		return
	}
	p, ok := byID[row.ProjectID]
	if !ok || !p.DiscussionsOn {
		s.notFound(w, r)
		return
	}
	posts, err := s.com.FeedPosts(ctx, []uuid.UUID{p.ID}, "", true, atomEntries)
	if err != nil {
		fail(err)
		return
	}
	entries, err := s.postEntries(ctx, posts, func(uuid.UUID) string { return s.abs("/" + org.Slug + "/" + p.Slug) })
	if err != nil {
		fail(err)
		return
	}
	self := s.abs("/orgs/" + org.Slug + "/anuncios.atom")
	writeAtom(w, r, atomFeed{
		Lang: string(idioma.Actual(ctx)), ID: self, Title: textos.ProyectoVariosAnunciosDe.T(ctx, org.Name), Subtitle: textos.ProyectoVariosAnunciosSubtitulo.T(ctx),
		Links:   []atomLink{{Rel: "self", Type: "application/atom+xml", Href: self}, {Rel: "alternate", Type: "text/html", Href: s.abs("/" + org.Slug)}},
		Entries: entries,
	}, newestPost(posts, org.CreatedAt.Time), false)
}

// orgActivityAtom es GET /orgs/{org}/actividad.atom: lo que pasó en sus proyectos públicos (lands que siguen en el tronco,
// versiones publicadas, discusiones abiertas y proyectos nuevos), sin cuenta.
func (s *Server) orgActivityAtom(w http.ResponseWriter, r *http.Request) {
	org, byID, ids, ok := s.orgFeedTarget(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	fail := func(err error) {
		s.logErr(r, err)
		s.fail(w, r, http.StatusInternalServerError, textos.ProyectoVariosNoLeerActividad.T(r.Context()), err.Error())
	}
	page := s.abs("/" + org.Slug)
	base := func(id uuid.UUID) string { return page + "/" + byID[id].Slug }
	name := func(id uuid.UUID) string { return org.Slug + "/" + byID[id].Slug }

	type item struct {
		At    time.Time `json:"-"`
		entry atomEntry
	}
	var items []item
	add := func(at time.Time, href, kind, title, summary string) {
		items = append(items, item{at, atomEntry{ID: href, Title: title, Updated: atomTime(at), Published: atomTime(at),
			Author: atomName{Name: org.Name}, Link: atomLink{Rel: "alternate", Type: "text/html", Href: href},
			Category: &atomCat{Term: kind}, Summary: summary, Content: atomText{Type: "text", Body: summary}}})
	}

	feed, err := s.com.Feed(ctx, community.FeedInput{Visible: ids, OrgIDs: []uuid.UUID{org.ID}, OrgProjects: ids,
		Days: orgActivityDays, Limit: atomEntries, NoReleases: true})
	if err != nil {
		fail(err)
		return
	}
	var motives []motiveIn
	for i := range feed {
		if feed[i].Kind == community.ItemWork {
			motives = append(motives, motiveIn{ProjectV: feed[i].ProjectID, text: &feed[i].Motive})
		}
	}
	s.titleMotivesIn(ctx, motives)
	for _, it := range feed {
		switch {
		case it.Kind == community.ItemWork && it.Kept > 0: // lo revertido del todo no sigue en el tronco
			what := strings.TrimSpace(it.Task)
			if what == "" {
				what = strings.TrimSpace(it.Motive)
			}
			if what == "" {
				what = textos.ComunCambios.T(ctx)
			}
			summary := textos.ProyectoVariosLandsSiguen.T(ctx, it.Kept) + textos.ProyectoVariosEnTroncoDe.T(ctx, name(it.ProjectID))
			if it.Motive != "" {
				summary += ". " + it.Motive
			}
			add(it.At, base(it.ProjectID)+"/cambio/"+strconv.FormatInt(it.LastTx, 10), "land", textos.ProyectoVariosQueEnProyecto.T(ctx, what, name(it.ProjectID)), summary)
		case it.Kind == community.ItemProject:
			add(it.At, base(it.ProjectID), "proyecto", textos.ProyectoVariosProyectoNuevo.T(ctx, name(it.ProjectID)), textos.ProyectoVariosSeCreoPublico.T(ctx, name(it.ProjectID)))
		}
	}

	releases, err := s.com.OrgReleases(ctx, ids, atomEntries)
	if err != nil {
		fail(err)
		return
	}
	for _, v := range releases {
		add(v.At, base(v.ProjectID)+"/versiones/"+v.Tag, "version", textos.ProyectoVariosVersionDe.T(ctx, v.Tag, name(v.ProjectID)),
			textos.ProyectoVariosSePublicoVersion.T(ctx, v.Tag, name(v.ProjectID), v.Title))
	}

	posts, err := s.com.FeedPosts(ctx, ids, "", false, atomEntries)
	if err != nil {
		fail(err)
		return
	}
	for _, p := range posts {
		href := base(p.ProjectID) + "/discusiones/" + strconv.Itoa(int(p.Number))
		kind, what := "discusion", textos.ProyectoVariosFeedDiscusion
		if p.Announcement {
			kind, what = "anuncio", textos.ProyectoVariosFeedAnuncio
		}
		line := what.T(ctx, name(p.ProjectID), p.Title)
		add(p.CreatedAt, href, kind, line, line+".")
	}

	sort.SliceStable(items, func(i, j int) bool { return items[i].At.After(items[j].At) })
	if len(items) > atomEntries {
		items = items[:atomEntries]
	}
	newest := org.CreatedAt.Time
	if len(items) > 0 {
		newest = items[0].At
	}
	self := s.abs("/orgs/" + org.Slug + "/actividad.atom")
	out := atomFeed{Lang: string(idioma.Actual(ctx)), ID: self, Title: textos.ProyectoVariosActividadDe.T(ctx, org.Name),
		Subtitle: textos.ProyectoVariosActividadSubtitulo.T(ctx),
		Links:    []atomLink{{Rel: "self", Type: "application/atom+xml", Href: self}, {Rel: "alternate", Type: "text/html", Href: page}}}
	for _, it := range items {
		out.Entries = append(out.Entries, it.entry)
	}
	writeAtom(w, r, out, newest, false)
}
