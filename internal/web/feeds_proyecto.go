package web

// Feeds de un proyecto público que no viven con su pantalla (docs/COMUNIDAD-WEB.md, «Feeds»):
// `/{org}/{proj}/para-empezar.atom`, las issues abiertas buenas para empezar (con `?para=agentes`, las aptas para agentes).
// Sin cuenta y solo de lo público: la respuesta no depende de quién pide, y en lo demás es el 404 de siempre.

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"net/http"
	"strconv"
	"strings"
	"time"

	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/idioma"
	"jighub/internal/labels"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

// writeAtom manda un feed. La etiqueta es la huella de lo que se manda, y quien guarda una copia (lector o caché de por medio)
// tiene que preguntar siempre: lo que se ocultó, se borró o pasó a privado no sigue saliendo de ella. No se manda fecha: al
// quitar algo que no es lo último la fecha no cambia y contestaría 304 con lo quitado.
func writeAtom(w http.ResponseWriter, r *http.Request, feed atomFeed, newest time.Time, private bool) {
	feed.Updated = atomTime(newest)
	taparFeed(&feed)
	var body bytes.Buffer
	body.WriteString(xml.Header)
	enc := xml.NewEncoder(&body)
	enc.Indent("", "  ")
	_ = enc.Encode(feed)
	sum := sha256.Sum256(body.Bytes())
	etag := `"` + hex.EncodeToString(sum[:16]) + `"`
	h := w.Header()
	h.Set("Content-Type", "application/atom+xml; charset=utf-8")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("ETag", etag)
	if private {
		h.Set("Cache-Control", "private, no-cache")
	} else {
		h.Set("Cache-Control", "public, no-cache")
	}
	if etagMatch(r.Header.Get("If-None-Match"), etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	_, _ = w.Write(body.Bytes())
}

func (s *Server) startersAtom(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, _ *store.User) {
	p := ref.Project
	if p.Visibility != authz.VisPublic || p.IssuesOff {
		s.notFound(w, r)
		return
	}
	if !s.anonFeed(w, r, p) {
		return
	}
	forAgents := r.URL.Query().Get("para") == "agentes"
	ctx := r.Context()
	label, query, title := labels.FirstChange, "", textos.ProyectoVariosParaEmpezarEn
	if forAgents {
		label, query, title = labels.AgentReady, "?para=agentes", textos.ProyectoVariosParaAgentesEn
	}
	res, err := s.com.Starters(ctx, community.StarterQuery{Label: label, Project: &p.ID, Limit: atomEntries})
	if err != nil {
		s.logErr(r, err)
		s.fail(w, r, http.StatusInternalServerError, textos.ProyectoVariosNoLeerParaEmpezar.T(ctx), err.Error())
		return
	}
	slug := ref.Org.Slug + "/" + p.Slug
	base := s.abs(ref.Base())
	self := base + "/para-empezar.atom" + query
	feed := atomFeed{Lang: string(idioma.Actual(ctx)), ID: self, Title: title.T(ctx, slug),
		Subtitle: textos.ProyectoVariosParaEmpezarSubtitulo.T(ctx, label),
		Links:    []atomLink{{Rel: "self", Type: "application/atom+xml", Href: self}, {Rel: "alternate", Type: "text/html", Href: base + "/contribuir"}}}
	newest := p.CreatedAt.Time
	for _, it := range res.Items {
		if it.CreatedAt.After(newest) {
			newest = it.CreatedAt
		}
		n := strconv.Itoa(int(it.Number))
		href := base + "/issues/" + n
		names := make([]string, len(it.Labels))
		for i, l := range it.Labels {
			names[i] = l.Name
		}
		sum := textos.ProyectoVariosIssueResumen.T(ctx, n, slug, strings.Join(names, ", "))
		feed.Entries = append(feed.Entries, atomEntry{
			ID: href, Title: it.Title, Updated: atomTime(it.CreatedAt), Published: atomTime(it.CreatedAt), Author: atomName{Name: slug},
			Link: atomLink{Rel: "alternate", Type: "text/html", Href: href}, Summary: sum, Content: atomText{Type: "text", Body: sum},
		})
	}
	writeAtom(w, r, feed, newest, false)
}
