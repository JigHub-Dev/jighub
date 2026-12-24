package web

import (
	"net/http"
	"regexp"
	"strconv"

	"jighub/internal/store"
	"jighub/internal/web/vistas/vbase"
)

// apiWritten es una escritura de la API sobre algo que tiene página viva: proyecto, qué, cuál y lo que se le hace.
var apiWritten = regexp.MustCompile(`^/api/v1/projects/([^/]+)/([^/]+)/(changes|issues|proposals|discussions)/(\d+)(?:/([a-z-]+))?`)

var apiLiveKinds = map[string]string{"changes": "conversacion", "issues": "conversacion:issue", "proposals": "conversacion:proposal", "discussions": "conversacion:discussion"}

// apiPersonal es lo que solo cambia para quien lo hace (o sube un informe aparte): no avisa a nadie, como en la web.
var apiPersonal = map[string]bool{"subscription": true, "visit": true, "reminder": true, "save-for-later": true, "viewed": true, "analysis": true}

// liveAPI avisa a las páginas abiertas de lo que se escribe por la API (jh y MCP), como pulseWrite con lo escrito en la web.
func (s *Server) liveAPI(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var m []string
		if s.vivo.bus != nil && r.Method != http.MethodGet && r.Method != http.MethodHead {
			m = apiWritten.FindStringSubmatch(r.URL.Path)
		}
		if m == nil || apiPersonal[m[5]] {
			next.ServeHTTP(w, r)
			return
		}
		sw := &statusWriter{ResponseWriter: w}
		next.ServeHTTP(sw, r)
		if sw.code >= http.StatusMultipleChoices {
			return
		}
		ctx := r.Context()
		org, err := s.q.GetOrgBySlug(ctx, m[1])
		if err != nil {
			return
		}
		p, err := s.q.ProjectBySlug(ctx, store.ProjectBySlugParams{OrgID: org.ID, Slug: m[2]})
		if err != nil {
			return
		}
		n, _ := strconv.ParseUint(m[4], 10, 64)
		s.pulse(vbase.ProjectRef{Org: org, Project: p}, apiLiveKinds[m[3]], n)
	})
}
