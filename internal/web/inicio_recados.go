package web

import (
	"context"
	"log/slog"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/esperapormi"
	"jighub/internal/idioma"
	"jighub/internal/issues"
	"jighub/internal/porrevisar"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vrevision"
)

// inicioRecados dice en la fila de cada agente atascado qué fue de lo último que u le mandó desde que se atascó: sin eso, la
// fila queda igual que antes de enviar y se le vuelve a escribir. rows va en el orden de things. Solo consulta si hay atascos.
func (s *Server) inicioRecados(ctx context.Context, u store.User, roles *authz.Authorizer, shown []store.Project, refs map[uuid.UUID]vbase.ProjectRef, things []esperapormi.Thing, rows []vrevision.InicioCosa) {
	sent := map[uuid.UUID][]issues.Errand{}
	for i, t := range things {
		if t.Kind != porrevisar.KindSaysStuck {
			continue
		}
		agent, answer := "", -1
		for k, a := range rows[i].Respuestas {
			for _, kv := range a.Campos {
				if a.Vuelve && kv[0] == "agente" {
					agent, answer = kv[1], k
				}
			}
		}
		if answer < 0 {
			continue // no puede escribirle: tampoco ha mandado nada
		}
		for _, p := range shown {
			ref := refs[p.ID]
			if ref.Org.Slug != t.Org || p.Slug != t.Project {
				continue
			}
			list, asked := sent[p.ID]
			if !asked {
				var err error
				if list, err = s.issues.ErrandsSeenBy(ctx, roles, actorOf(&u), p, convProject(ref)); err != nil {
					slog.WarnContext(ctx, "inicio: recados", "proyecto", p.Slug, "error", err)
				}
				sent[p.ID] = list
			}
			for _, e := range list { // los nuevos primero
				if e.Author == nil || *e.Author != u.ID || !strings.EqualFold(e.Agent, agent) || e.CreatedAt.Before(t.Since) {
					continue
				}
				rows[i].Recado, rows[i].RecadoEn = inicioRecadoEstado(e.State(s.issues.Now())).T(ctx, inicioRecorte(e.Text)), e.CreatedAt
				rows[i].Respuestas[answer].Abrir = textos.InicioRecadoOtro.T(ctx)
				break
			}
		}
	}
}

func inicioRecadoEstado(state string) idioma.Con1[string] {
	switch state {
	case issues.ErrandRead:
		return textos.InicioRecadoLeido
	case issues.ErrandDelivered:
		return textos.InicioRecadoEntregado
	case issues.ErrandExpired:
		return textos.InicioRecadoCaducado
	}
	return textos.InicioRecadoPendiente
}

// inicioRecorte deja el recado en lo que cabe en la fila, sin el punto final: va entre comillas dentro de otra frase.
func inicioRecorte(s string) string {
	const most = 80
	s = strings.TrimSuffix(s, ".")
	if utf8.RuneCountInString(s) <= most {
		return s
	}
	return string([]rune(s)[:most-1]) + "…"
}
