package web

// GET /{org}/{proj}/insignia/entorno/{nombre}.svg: qué @N hay en un entorno. Solo si el entorno la publica y el proyecto se ve
// sin cuenta; lo demás del despliegue sigue sin verlo un visitante.

import (
	"net/http"
	"strconv"
	"strings"

	"jighub/internal/textos"
)

func (s *Server) environmentBadge(w http.ResponseWriter, r *http.Request) {
	p, estilo, ok := s.badgeAccess(w, r)
	if !ok {
		return
	}
	name, found := strings.CutSuffix(r.PathValue("archivo"), ".svg")
	if !found {
		badgeNotFound(w)
		return
	}
	tx, shown, err := s.deploys.Badge(r.Context(), p, name)
	b, status := Badge{Kind: badgeVersion, Label: clip(name, 40), Value: textos.EntregaDBadgeNothingYet.T(r.Context())}, http.StatusOK
	switch {
	case err != nil:
		s.logErr(r, err)
		b.Kind, b.Value, status = badgeSinDatos, textos.ComunidadGenteInsSinDatos.T(r.Context()), http.StatusServiceUnavailable
	case !shown:
		badgeNotFound(w)
		return
	case tx > 0:
		b.Value = "@" + strconv.FormatUint(tx, 10)
	}
	writeBadge(w, r, RenderBadge(b, estilo), status)
}

// envBadgeMarkdown es lo que se pega en un README.
func envBadgeMarkdown(base, path, name string) string {
	return "[![" + name + "](" + strings.TrimRight(base, "/") + path + "/insignia/entorno/" + name + ".svg)](" + strings.TrimRight(base, "/") + path + ")"
}
