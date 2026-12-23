package web

import (
	"net/http"

	"github.com/google/uuid"

	"jighub/internal/community"
	"jighub/internal/store"
	"jighub/internal/web/vistas/vbase"
)

// Para ti (/actividad/para-ti): proyectos que quien mira no destaca ni observa y que tocan lo que sigue, cada uno con sus
// razones. Las reglas están en community/para_ti.go; el alcance es el de la galería.

func (s *Server) forYouPage(w http.ResponseWriter, r *http.Request, u store.User) {
	ctx := r.Context()
	fail := func(err error) {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer las sugerencias", err.Error())
	}
	vm := vbase.ForYouVM{Page: s.pageFor(w, r, u, "Para ti", "actividad", vbase.Crumb{Label: "Actividad", Href: "/actividad"}, vbase.Crumb{Label: "Para ti"})}
	found, err := s.com.ForYou(ctx, u.ID, s.galleryScope(r, &u), community.ForYouMax)
	if err != nil {
		fail(err)
		return
	}
	if len(found) > 0 {
		ids := make([]uuid.UUID, len(found))
		for i, f := range found {
			ids[i] = f.ID
		}
		cards, _, err := s.com.Gallery(ctx, community.GalleryQuery{Only: ids, Limit: len(ids)})
		if err != nil {
			fail(err)
			return
		}
		s.markHelpWantedGallery(ctx, &u, cards)
		byID := make(map[uuid.UUID]community.GalleryCard, len(cards))
		for _, c := range cards {
			byID[c.ID] = c
		}
		for _, f := range found {
			if c, ok := byID[f.ID]; ok {
				vm.Items = append(vm.Items, vbase.ForYouItemVM{Card: c, Reasons: f.Reasons})
			}
		}
	}
	s.render(w, r, http.StatusOK, vbase.ForYouPageT(vm))
}
