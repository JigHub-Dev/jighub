package web

// Qué versión de una propuesta vio de verdad cada quien. La página de resumen no enseña el diff y se refresca sola: quien revisó
// la versión 1 en «Archivos» y vuelve no puede unir ni aprobar la 2 sin haberla visto. La isla del diff, después de pintarlo,
// manda un POST con la versión pintada y ahí queda en una galleta de esa propuesta. Un GET no la toca: una imagen o un enlace
// puestos por quien propone no «ven» nada. Sin galleta no se ha visto ninguna. La galleta dice de quién es (cuenta:versión): en un
// navegador compartido, lo que vio una cuenta no vale para la que entra después.

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"jighub/internal/store"
	"jighub/internal/web/vistas/vbase"
)

const seenCookie = "jh_vista"

const notSeenMessage = "En este navegador todavía no se ha mostrado el diff de la propuesta. Mira sus cambios en «Archivos» y vuelve a pulsar."

// propSeen anota la versión que la isla acaba de pintar. El POST pasa por el control de mismo origen, como cualquier otro.
func (s *Server) propSeen(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	pr, ok := s.propLoad(w, r, ref)
	if !ok {
		return
	}
	var in struct {
		Version int `json:"version"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<10)
	if u == nil || json.NewDecoder(r.Body).Decode(&in) != nil || in.Version < 1 || in.Version > pr.Rev {
		s.writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Versión no válida."})
		return
	}
	http.SetCookie(w, &http.Cookie{Name: seenCookie, Value: u.ID.String() + ":" + strconv.Itoa(in.Version), Path: ref.Base() + "/propuestas/" + strconv.Itoa(pr.Number),
		MaxAge: 30 * 24 * 3600, HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: s.cfg.Secure()})
	s.writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// seenVersion es la última versión cuyo diff se le pintó a esta cuenta en este navegador (0: ninguna).
func seenVersion(r *http.Request, u *store.User) int {
	c, err := r.Cookie(seenCookie)
	if err != nil || u == nil {
		return 0
	}
	who, rev, _ := strings.Cut(c.Value, ":")
	if who != u.ID.String() {
		return 0
	}
	v, _ := strconv.Atoi(rev)
	return max(v, 0)
}

// reviewedVersion es la versión sobre la que actúa un formulario: la que manda, y nunca una posterior al último diff visto.
func reviewedVersion(r *http.Request, u *store.User) int {
	v, _ := strconv.Atoi(r.FormValue("version"))
	return min(v, seenVersion(r, u))
}
