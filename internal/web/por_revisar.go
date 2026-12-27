package web

// «No me toca»: quitarse de una revisión que le pidieron a quien pulsa (internal/porrevisar).

import (
	"net/http"
	"strconv"

	"jighub/internal/porrevisar"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

// porRevisarQuitarme quita la petición hecha a quien pulsa y vuelve a Inicio.
func (s *Server) porRevisarQuitarme(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	number, _ := strconv.Atoi(r.PostFormValue("propuesta"))
	change, _ := strconv.ParseUint(r.PostFormValue("cambio"), 10, 63)
	if (number > 0) == (change > 0) || number < 0 {
		s.notFound(w, r)
		return
	}
	removed, err := porrevisar.Decline(r.Context(), s.q, s.props, s.reviews, ref.Project, convProject(ref), actorOf(&u), convActor(u), number, change)
	if err == nil && !removed {
		err = errString(textos.EsperaSinRevisionPedida.T(r.Context()))
	}
	s.finish(w, r, "/", err, textos.EsperaRevisionQuitada.T(r.Context()))
}
