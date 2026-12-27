package web

// Lo que se lleva de un tope, en la página donde se gasta. Las cifras salen del mismo contador que decide el 429; sin nada
// gastado, o sin tope, no se dice nada.

import (
	"context"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/idioma"
	"jighub/internal/textos"
	"jighub/internal/tope"
)

// usoDelTope es la línea de un tope por tiempo: cuánto va y, si ya no cabe, cuándo vuelve a caber. subible: el tope lo cambia
// la administración.
func usoDelTope(ctx context.Context, line idioma.Con2[int64, int64], c tope.Consumo, subible bool) string {
	if c.Limit <= 0 || c.Used == 0 {
		return ""
	}
	out := line.T(ctx, c.Used, c.Limit)
	if c.Full() && !c.FreesAt.IsZero() {
		out += " " + textos.TopesVuelveEn.T(ctx, tope.Wait(time.Until(c.FreesAt)))
		if subible {
			out += " " + textos.TopesLoSube.T(ctx)
		}
	}
	return out
}

// usoProyectos es cuántos proyectos lleva hoy quien va a crear uno.
func (s *Server) usoProyectos(ctx context.Context, user uuid.UUID) string {
	c, limited, err := s.accounts.Daily.Usage(ctx, user)
	if err != nil {
		slog.Error("no se pudo leer cuántos proyectos lleva la cuenta", "error", err)
	}
	if !limited || err != nil {
		return ""
	}
	return usoDelTope(ctx, textos.TopesUsoProyectos, c, true)
}

// usoInvitaciones son las que quien mira mandó hoy y las que la organización tiene sin contestar.
func (s *Server) usoInvitaciones(ctx context.Context, c accounts.Caller, org uuid.UUID) string {
	sent := s.usoCuenta(ctx, c, "invitations_sent", textos.TopesUsoInvitaciones, false)
	pending, err := s.accounts.PendingInvitesUsage(ctx, org)
	if err != nil {
		slog.Error("no se pudieron contar las invitaciones sin contestar", "error", err)
		return sent
	}
	if pending.Used == 0 {
		return sent
	}
	return strings.TrimSpace(sent + " " + textos.TopesUsoSinContestar.T(ctx, pending.Used, pending.Limit))
}

// usoCuenta es la línea del tope key de los que lleva la cuenta (agentes, invitaciones).
func (s *Server) usoCuenta(ctx context.Context, c accounts.Caller, key string, line idioma.Con2[int64, int64], subible bool) string {
	all, err := s.accounts.Usage(ctx, c)
	if err != nil {
		slog.Error("no se pudo leer el consumo de la cuenta", "error", err)
		return ""
	}
	for _, l := range all {
		if l.Key == key {
			return usoDelTope(ctx, line, l, subible)
		}
	}
	return ""
}
