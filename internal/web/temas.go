package web

// Seguir un tema desde el inicio filtrado por él (docs/diseno/SEGUIR-UN-TEMA.md).

import (
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"jighub/internal/community"
	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// topicAtom es el feed de un tema: sus proyectos públicos, sin cuenta.
func (s *Server) topicAtom(w http.ResponseWriter, r *http.Request) {
	topic := community.CleanFilter(r.URL.Query().Get("tema"))
	if topic == "" || !community.ValidTopic(topic) {
		s.notFound(w, r)
		return
	}
	if !s.anonFeeds(w, r) {
		return
	}
	found, err := s.com.NewInTopic(r.Context(), topic, atomEntries)
	if err != nil {
		s.logErr(r, err)
		s.fail(w, r, http.StatusInternalServerError, textos.ComunidadGenteGaleriaFallo.T(r.Context()), idioma.Mensaje(r.Context(), err))
		return
	}
	site := strings.TrimRight(s.cfg.BaseURL, "/")
	page := site + "/?" + url.Values{"tema": {topic}}.Encode()
	feed := atomFeed{
		Lang: string(idioma.Actual(r.Context())), ID: page, Title: textos.ComunidadGenteProyectosDeTema.T(r.Context(), topic), Subtitle: textos.ComunidadGenteTemaSubtitulo.T(r.Context()),
		Links: []atomLink{{Rel: "self", Type: "application/atom+xml", Href: site + "/temas.atom?" + url.Values{"tema": {topic}}.Encode()}, {Rel: "alternate", Type: "text/html", Href: page}},
	}
	var newest time.Time
	for _, p := range found {
		if p.CreatedAt.After(newest) {
			newest = p.CreatedAt
		}
		name := p.OrgSlug + "/" + p.ProjectSlug
		href := site + "/" + name
		feed.Entries = append(feed.Entries, atomEntry{ID: href, Title: name, Updated: atomTime(p.CreatedAt), Published: atomTime(p.CreatedAt),
			Author: atomName{Name: p.OrgSlug}, Link: atomLink{Rel: "alternate", Type: "text/html", Href: href},
			Summary: p.Description, Content: atomText{Type: "text", Body: p.Description}})
	}
	writeAtom(w, r, feed, newest, false)
}

func (s *Server) followTopicPost(w http.ResponseWriter, r *http.Request, u store.User) {
	if !s.formOrFail(w, r) {
		return
	}
	topic := community.CleanFilter(r.PostFormValue("tema"))
	if topic == "" {
		s.fail(w, r, http.StatusBadRequest, textos.ComunidadGenteFaltaTema.T(r.Context()), textos.ComunidadGenteEligeTema.T(r.Context()))
		return
	}
	to := local(r.PostFormValue("volver"), "/?"+url.Values{"tema": {topic}}.Encode())
	if r.PostFormValue("accion") == "quitar" {
		s.finish(w, r, to, comErr(s.com.UnfollowTopic(r.Context(), u.ID, topic)), "")
		return
	}
	err := s.com.FollowTopic(r.Context(), u.ID, topic)
	if errors.Is(err, community.ErrTooManyTopics) {
		s.fail(w, r, http.StatusConflict, textos.ComunidadGenteDemasiadosTemas.T(r.Context()), idioma.Mensaje(r.Context(), err))
		return
	}
	s.finish(w, r, to, comErr(err), textos.ComunidadGenteSiguesTema.T(r.Context(), topic))
}
