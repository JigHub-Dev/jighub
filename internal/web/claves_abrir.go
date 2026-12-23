package web

import (
	"errors"
	"maps"
	"net/http"
	"slices"

	"jighub/internal/claves"
	"jighub/internal/store"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
)

// allowedSecrets son las rutas que se confirmaron en el aviso.
func allowedSecrets(r *http.Request) []string {
	if formVal(r, "confirmo") != "1" {
		return nil
	}
	return r.PostForm["secreto"]
}

// claveStop pinta el aviso si err es que hay claves o que falta mirar la historia, y dice si lo hizo. back es la página de la
// que venía el formulario.
func (s *Server) claveStop(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User, err error, title, back string) bool {
	var stop *claves.Stop
	if !errors.As(err, &stop) {
		return false
	}
	vm := vcodigo.ClaveStopVM{Stop: stop, Title: title, Action: r.URL.Path, Back: back, Secrets: ref.Base() + "/claves",
		Page: s.lite(w, r, ref, u, "", title, vbase.Crumb{Label: title})}
	for _, name := range slices.Sorted(maps.Keys(r.PostForm)) {
		switch name {
		case "secreto", "confirmo":
		case "token":
			vm.Token = formVal(r, "token") != ""
		default:
			for _, v := range r.PostForm[name] {
				vm.Hidden = append(vm.Hidden, vcodigo.FormField{Name: name, Value: v})
			}
		}
	}
	w.Header().Set("Cache-Control", "no-store") // dice dónde hay claves
	s.render(w, r, http.StatusUnprocessableEntity, vcodigo.ClaveStopView(vm))
	return true
}
