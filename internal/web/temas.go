package web

// Seguir un tema desde el inicio filtrado por él (docs/diseno/SEGUIR-UN-TEMA.md).

import (
	"encoding/xml"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"jighub/internal/community"
	"jighub/internal/store"
)

// topicAtom es el feed de un tema: sus proyectos públicos, sin cuenta.
func (s *Server) topicAtom(w http.ResponseWriter, r *http.Request) {
	topic := community.CleanFilter(r.URL.Query().Get("tema"))
	if topic == "" || !community.ValidTopic(topic) {
		s.notFound(w, r)
		return
	}
	found, err := s.com.NewInTopic(r.Context(), topic, atomEntries)
	if err != nil {
		s.logErr(r, err)
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer los proyectos", err.Error())
		return
	}
	site := strings.TrimRight(s.cfg.BaseURL, "/")
	page := site + "/?" + url.Values{"tema": {topic}}.Encode()
	feed := atomFeed{
		Lang: "es", ID: page, Title: "Proyectos de " + topic, Subtitle: "Los proyectos públicos con este tema, del más nuevo al más viejo.",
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
	feed.Updated = atomTime(newest)
	h := w.Header()
	h.Set("Content-Type", "application/atom+xml; charset=utf-8")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "public, max-age=300")
	_, _ = w.Write([]byte(xml.Header))
	enc := xml.NewEncoder(w)
	enc.Indent("", "  ")
	_ = enc.Encode(feed)
}

func (s *Server) followTopicPost(w http.ResponseWriter, r *http.Request, u store.User) {
	if !s.formOrFail(w, r) {
		return
	}
	topic := community.CleanFilter(r.PostFormValue("tema"))
	if topic == "" {
		s.fail(w, r, http.StatusBadRequest, "Falta el tema", "Elige un tema en el inicio.")
		return
	}
	to := local(r.PostFormValue("volver"), "/?"+url.Values{"tema": {topic}}.Encode())
	if r.PostFormValue("accion") == "quitar" {
		s.finish(w, r, to, s.com.UnfollowTopic(r.Context(), u.ID, topic), "")
		return
	}
	err := s.com.FollowTopic(r.Context(), u.ID, topic)
	if errors.Is(err, community.ErrTooManyTopics) {
		s.fail(w, r, http.StatusConflict, "Demasiados temas", err.Error())
		return
	}
	s.finish(w, r, to, err, "Sigues "+topic+": sus proyectos públicos nuevos aparecen en Actividad.")
}
