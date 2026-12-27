package web

import (
	"context"
	"net/http"

	"github.com/google/uuid"

	"jighub/internal/community"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcomunidad"
)

// Insignias de logros sobrias (en el código «logros», para no confundirlas con la insignia SVG del estado del tronco, insignia.go) (internal/community/badges.go): hechos verificables en una fila discreta del perfil y una página
// pública que explica la regla de cada una. Sin niveles, puntos ni ranking.

// ownProjectIDs son los proyectos visibles de organizaciones en las que la cuenta (su responsable, si es un agente) es dueña:
// lo propio no cuenta como aporte.
func (s *Server) ownProjectIDs(ctx context.Context, who store.User, visible []store.Project) []uuid.UUID {
	root := community.Root(who)
	orgs, err := s.q.ListOrgsForUser(ctx, root)
	if err != nil {
		return nil
	}
	owner := map[uuid.UUID]bool{}
	for _, o := range orgs {
		if o.Role == "owner" {
			owner[o.ID] = true
		}
	}
	var out []uuid.UUID
	for _, p := range visible {
		if owner[p.OrgID] {
			out = append(out, p.ID)
		}
	}
	return out
}

// logrosOf calcula las insignias de una cuenta sobre lo que quien mira puede ver.
func (s *Server) logrosOf(ctx context.Context, who store.User, fam []store.User, handles []string, visible []store.Project, ids []uuid.UUID, stats *community.PersonStats) []vbase.LogroVM {
	bs, err := s.com.Badges(ctx, community.BadgeScope{Who: who, Family: fam, Handles: handles, Visible: ids, Own: s.ownProjectIDs(ctx, who, visible), AsPerson: who.Kind != "agent", Stats: stats})
	if err != nil {
		return nil
	}
	out := make([]vbase.LogroVM, len(bs))
	for i, b := range bs {
		out[i] = vbase.LogroVM{Key: b.Key, Name: b.NameIn(ctx), Detail: b.DetailIn(ctx), Rule: b.RuleIn(ctx), Since: b.Since}
	}
	return out
}

func (s *Server) logrosAyuda(w http.ResponseWriter, r *http.Request) {
	viewer, logged := s.currentUser(r)
	var up *store.User
	if logged {
		up = &viewer
	}
	vm := vcomunidad.LogrosAyudaVM{Page: s.liteUser(w, r, up, "", textos.ComunidadGenteInsigniaQueSignifica.T(r.Context()), vbase.Crumb{Label: textos.ComunidadGenteInsigniasTitulo.T(r.Context())}), Rules: community.BadgeRules()}
	s.render(w, r, http.StatusOK, vcomunidad.LogrosAyudaPage(vm))
}
