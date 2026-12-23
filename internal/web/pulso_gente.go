package web

// /{org}/{proyecto}/comunidad/gente: quién ayuda en el proyecto y con quién responde por cada agente. Las reglas de quién sale son
// de community.Contributors.

import (
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"jighub/internal/community"
	"jighub/internal/store"
)

// PeopleVM es la pantalla «Quién contribuye».
type PeopleVM struct {
	Page Page
	Ref  ProjectRef
	Days int // 0: desde siempre
	Data community.Contributors
	// La ayuda anotada a mano (reconocidas.go): a quien mantiene, el formulario y la lista; a cada cual, lo suyo.
	Maintains bool
	Noted     []community.CreditRow
	Mine      []community.CreditRow
}

func (s *Server) peoplePage(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	ctx := r.Context()
	vm := PeopleVM{Ref: ref, Days: community.ContributorDays(r.URL.Query().Get("dias"))}
	from, to := community.ContributorWindow(vm.Days, time.Now())
	data, err := s.com.Contributors(ctx, actorOf(u), ref.Project, from, to)
	if err != nil {
		slog.ErrorContext(ctx, "quién contribuye", "proyecto", ref.Project.ID, "error", err)
		s.fail(w, r, http.StatusServiceUnavailable, "No pudimos leer quién contribuye", "Falló la lectura de la base de datos. Vuelve a cargar en unos segundos.")
		return
	}
	vm.Data = data
	s.peopleCredits(ctx, &vm, u)
	vm.Page = s.lite(w, r, ref, u, "comunidad", "Quién contribuye", Crumb{Label: "Comunidad", Href: ref.Base() + "/comunidad"}, Crumb{Label: "Quién contribuye"})
	s.render(w, r, http.StatusOK, peoplePageView(vm))
}

var peopleRanges = []int{30, 90, 365, 0}

func peopleRangeLabel(days int) string {
	switch days {
	case 0:
		return "Desde siempre"
	case 365:
		return "Un año"
	}
	return strconv.Itoa(days) + " días"
}

// unnamedText dice cuántas cuentas ayudaron sin publicar su perfil.
func unnamedText(n int) string {
	if n == 1 {
		return "Además ayudó una cuenta que no publica su perfil."
	}
	return "Además ayudaron " + strconv.Itoa(n) + " cuentas que no publican su perfil."
}
