package web

import (
	"net/http"

	"jighub/internal/conv"
	"jighub/internal/store"
	"jighub/internal/web/vistas/vbase"
)

// Seguir o silenciar una propuesta desde su ficha. Pide project.read y cuenta.

func init() {
	for k, v := range map[string][2]string{
		"prop-seguida":         {"ok", "Sigues esta propuesta: recibirás sus avisos."},
		"prop-silenciada":      {"ok", "Propuesta silenciada. Solo te avisaremos si te mencionan o te piden revisarla."},
		"prop-silenciada-todo": {"ok", "Propuesta silenciada del todo, también las menciones y los pedidos de revisión."},
	} {
		flashTexts[k] = v
	}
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
		s.fail(w, r, http.StatusInternalServerError, "No pudimos cambiar tus avisos", err.Error())
		return
	}
	s.done(w, r, ref, code, "avisos")
}
