package web

// La línea del semanal con lo que espera respuesta de quien mantiene (community/esperan.go). No hace salir ningún correo: solo
// se añade a uno que ya iba a salir.

import (
	"context"
	"log/slog"
	"strconv"

	"github.com/google/uuid"

	"jighub/internal/community"
	"jighub/internal/hoy"
	"jighub/internal/secciones"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

const (
	digestAwaitingLooked   = 200 // proyectos visibles de los que es miembro que se miran
	digestAwaitingProjects = 20  // de los que mantiene, cuántos se cuentan
)

// weeklyAwaiting cuenta lo que espera respuesta en los proyectos que u mantiene, una parte por proyecto («org/app 3»), y da
// sus identificadores.
func (s *Server) weeklyAwaiting(ctx context.Context, u store.User, a hoy.Access) (parts []string, ids []uuid.UUID) {
	if s.com == nil || a.Member == nil {
		return nil, nil
	}
	looked, mine := 0, 0
	for _, p := range a.Projects {
		if looked >= digestAwaitingLooked || mine >= digestAwaitingProjects {
			break
		}
		if !a.Member(p) {
			continue
		}
		looked++
		if !s.canModerate(ctx, &u, vbase.ProjectRef{Project: p}) {
			continue
		}
		mine++
		may := community.AwaitingMay{Account: &u, Person: true} // el semanal es correo de una persona
		if !secciones.Off(p, secciones.Wiki) {
			wiki, err := s.wiki.Maintains(ctx, p, wikiWho(&u))
			if err != nil {
				slog.WarnContext(ctx, "resumen semanal: sugerencias a la wiki", "proyecto", p.ID, "error", err)
			}
			may.Wiki = wiki && err == nil
		}
		list, more, err := s.com.AwaitingReply(ctx, actorOf(&u), p, community.DefaultAwaitingDays, may)
		if err != nil {
			slog.WarnContext(ctx, "resumen semanal: lo que espera respuesta", "proyecto", p.ID, "error", err)
			continue
		}
		if len(list) == 0 {
			continue
		}
		org, err := s.q.GetOrg(ctx, p.OrgID)
		if err != nil {
			slog.WarnContext(ctx, "resumen semanal: organización", "proyecto", p.ID, "error", err)
			continue
		}
		count := strconv.Itoa(len(list))
		if more {
			count = textos.EnjambreParteMasDe.T(ctx, count)
		}
		parts = append(parts, org.Slug+"/"+p.Slug+" "+count)
		ids = append(ids, p.ID)
	}
	return parts, ids
}
