package web

import (
	"context"
	"net/http"
	"time"

	"github.com/google/uuid"

	"jighub/internal/community"
	"jighub/internal/store"
)

// Insignias de logros sobrias (en el código «logros», para no confundirlas con la insignia SVG del estado del tronco, insignia.go) (internal/community/badges.go): hechos verificables en una fila discreta del perfil y una página
// pública que explica la regla de cada una. Sin niveles, puntos ni ranking.

// LogroVM es una insignia para mostrar.
type LogroVM struct {
	Key    string
	Name   string
	Detail string
	Rule   string
	Since  time.Time
}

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
func (s *Server) logrosOf(ctx context.Context, who store.User, fam []store.User, visible []store.Project, ids []uuid.UUID) []LogroVM {
	bs, err := s.com.Badges(ctx, community.BadgeScope{Who: who, Family: fam, Visible: ids, Own: s.ownProjectIDs(ctx, who, visible), AsPerson: who.Kind != "agent"})
	if err != nil {
		return nil
	}
	out := make([]LogroVM, len(bs))
	for i, b := range bs {
		out[i] = LogroVM{Key: b.Key, Name: b.Name, Detail: b.Detail, Rule: b.Rule, Since: b.Since}
	}
	return out
}

// LogrosAyudaVM es la página «Qué significa cada insignia».
type LogrosAyudaVM struct {
	Page
	Rules []community.BadgeRule
}

func (s *Server) logrosAyuda(w http.ResponseWriter, r *http.Request) {
	viewer, logged := s.currentUser(r)
	var up *store.User
	if logged {
		up = &viewer
	}
	vm := LogrosAyudaVM{Page: s.liteUser(w, r, up, "", "Qué significa cada insignia", Crumb{Label: "Insignias"}), Rules: community.BadgeRules()}
	s.render(w, r, http.StatusOK, logrosAyudaPage(vm))
}
