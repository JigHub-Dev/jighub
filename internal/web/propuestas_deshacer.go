package web

import (
	"net/http"
	"strconv"

	"jighub/internal/store"
	"jighub/internal/web/vistas/vbase"
)

func init() {
	flashTexts["prop-deshacer"] = [2]string{"ok", "Se abrió esta propuesta, que deshace la anterior. No entra nada hasta que se revise y se una."}
}

// propUndo abre una propuesta que deshace una ya unida (proposals.ProposeRevert) y lleva a ella.
func (s *Server) propUndo(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	pr, ok := s.propLoad(w, r, ref)
	if !ok {
		return
	}
	out, err := s.props.ProposeRevert(r.Context(), ref.Project, u, pr.Number, r.FormValue("motivo"))
	if err != nil {
		s.propActionFail(w, r, ref, u, pr, err)
		return
	}
	if out.AlreadyOpen {
		s.setFlash(w, "prop-ya-abierta")
	} else {
		s.setFlash(w, "prop-deshacer")
	}
	http.Redirect(w, r, ref.Base()+"/propuestas/"+strconv.Itoa(out.Number), http.StatusSeeOther)
}
