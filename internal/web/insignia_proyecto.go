package web

// Las otras dos insignias del README (docs/COMUNIDAD-WEB.md, «Insignia»), junto a la del estado (insignia.go):
// GET /{org}/{proj}/insignia/version.svg, la última versión publicada que no es preliminar, y
// GET /{org}/{proj}/insignia/tareas.svg[?para=agentes], cuántas issues hay abiertas para empezar.
// Mismas reglas: solo de lo que un anónimo puede leer, sin scripts ni recursos.

import (
	"net/http"

	"jighub/internal/community"
	"jighub/internal/labels"
	"jighub/internal/textos"
)

const (
	badgeVersion = "version"
	badgeTareas  = "tareas"
)

func (s *Server) versionBadge(w http.ResponseWriter, r *http.Request) {
	p, estilo, ok := s.badgeAccess(w, r)
	if !ok {
		return
	}
	b, status := Badge{Kind: badgeVersion, Label: textos.EntregaFInsVersion.T(r.Context()), Value: textos.EntregaFInsSinPublicar.T(r.Context())}, http.StatusOK
	rel, err := s.rels.Latest(r.Context(), p.ID)
	switch {
	case err != nil:
		s.logErr(r, err)
		b.Kind, b.Value, status = badgeSinDatos, textos.EntregaFInsSinDatos.T(r.Context()), http.StatusServiceUnavailable
	case rel != nil:
		if b.Value = clip(rel.Tag, 40); b.Value == "" { // una etiqueta hecha solo de marcas que clip quita
			b.Value = textos.EntregaFInsPublicada.T(r.Context())
		}
	}
	writeBadge(w, r, RenderBadge(b, estilo), status)
}

func (s *Server) startersBadge(w http.ResponseWriter, r *http.Request) {
	p, estilo, ok := s.badgeAccess(w, r)
	if !ok {
		return
	}
	if p.IssuesOff {
		w.Header().Set("Cache-Control", "public, max-age=10")
		http.Error(w, textos.EntregaFInsNoEncontrado.T(r.Context()), http.StatusNotFound)
		return
	}
	label, name := labels.FirstChange, textos.EntregaFInsEmpezar.T(r.Context())
	if r.URL.Query().Get("para") == "agentes" {
		label, name = labels.AgentReady, textos.EntregaFInsAgentes.T(r.Context())
	}
	res, err := s.com.Starters(r.Context(), community.StarterQuery{Label: label, Project: &p.ID, Limit: 1})
	n := res.Total
	b, status := Badge{Kind: badgeTareas, Label: name, Value: textos.EntregaFInsNingunaAhora.T(r.Context())}, http.StatusOK
	switch {
	case err != nil:
		s.logErr(r, err)
		b.Kind, b.Value, status = badgeSinDatos, textos.EntregaFInsSinDatos.T(r.Context()), http.StatusServiceUnavailable
	case n > 0:
		b.Value = textos.EntregaFInsTareas.T(r.Context(), int(n))
	}
	writeBadge(w, r, RenderBadge(b, estilo), status)
}
