package web

// Mientras se escribe el título de un issue o de una discusión, el formulario enseña los que se parecen.

import (
	"log/slog"
	"net/http"
	"strings"
	"unicode/utf8"

	"jighub/internal/community"
	"jighub/internal/store"
)

// DuplicatesVM son los parecidos que se ofrecen bajo el título.
type DuplicatesVM struct {
	Base  string // …/issues/ o …/discusiones/
	Items []community.DuplicateCandidate
}

func (s *Server) duplicateIssues(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	s.duplicates(w, r, ref, u, false)
}

func (s *Server) duplicateDiscussions(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	s.duplicates(w, r, ref, u, true)
}

func (s *Server) duplicates(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User, discussions bool) {
	vm := DuplicatesVM{Base: ref.Base() + "/issues/"}
	if discussions {
		vm.Base = ref.Base() + "/discusiones/"
	}
	title := strings.TrimSpace(r.URL.Query().Get("titulo"))
	// Solo lo usa el formulario de quien ya entró: sin sesión no se busca.
	if u != nil && title != "" && utf8.RuneCountInString(title) <= 200 && (!discussions || ref.Project.DiscussionsOn) {
		var err error
		if vm.Items, err = s.com.PossibleDuplicates(r.Context(), ref.Project, discussions, title); err != nil {
			slog.ErrorContext(r.Context(), "posibles duplicados", "proyecto", ref.Project.ID, "error", err)
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	s.render(w, r, http.StatusOK, duplicatesList(vm))
}
