package web

import (
	"net/http"

	"jighub/internal/conv"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

// Seguir o silenciar una propuesta desde su ficha. Pide project.read y cuenta.

func init() {
	flashAdd("prop-seguida", "ok", textos.RevisionPropuestasAvisoSeguida)
	flashAdd("prop-silenciada", "ok", textos.RevisionPropuestasAvisoSilenciada)
	flashAdd("prop-silenciada-todo", "ok", textos.RevisionPropuestasAvisoSilenciadaTodo)
}

// propSubscription: el panel «Avisos». Campo: accion = seguir | silenciar | silenciar-todo.
func (s *Server) propSubscription(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	pr, ok := s.propLoad(w, r, ref)
	if !ok {
		return
	}
	state, code := conv.SubSubscribed, "prop-seguida"
	switch r.FormValue("accion") {
	case "silenciar":
		state, code = conv.SubMuted, "prop-silenciada"
	case "silenciar-todo":
		state, code = conv.SubMutedAll, "prop-silenciada-todo"
	}
	if err := s.props.SetFollow(r.Context(), ref.Project, pr.Number, u.ID, state); err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.RevisionPropuestasNoCambiamosTusAvisos.T(r.Context()), err.Error())
		return
	}
	s.done(w, r, ref, code, "avisos")
}
