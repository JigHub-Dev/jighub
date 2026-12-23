package web

import (
	"context"
	"log/slog"
	"strconv"
	"time"

	"github.com/google/uuid"

	"jighub/internal/community"
	"jighub/internal/notify"
	"jighub/internal/web/ui"
)

// Resumen semanal de lo que sigues: cuentas, organizaciones y temas (COMUNIDAD §8). Lo corre el bucle de mantenimiento cada hora y es
// idempotente: la primera pasada de cada semana ISO de cada persona deja un evento con su clave (haya o no algo que contar),
// y las demás no hacen nada. Nunca avisa de estrellas ni de seguidores nuevos.

// followDigestDays es la ventana del resumen.
const followDigestDays = 7

// followDigests deja el resumen de la semana de `now` a cada persona que sigue algo. Devuelve cuántos dejó con algo que
// contar. Si una persona no tiene nada que contar se anota igual (evento «sin novedades», que no notifica) para no volver a
// calcularlo cada hora.
func (s *Server) followDigests(ctx context.Context, now time.Time) (int, error) {
	ids, err := s.q.ListFollowerIDs(ctx)
	if err != nil {
		return 0, err
	}
	hub := s.vivo.hub // con la cola, el resumen se guarda con su reparto
	if hub == nil {
		hub = notify.New(s.q, nil, nil)
	}
	year, week := now.UTC().ISOWeek()
	sent := 0
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return sent, err
		}
		key := notify.FollowDigestKey(id, year, week)
		if done, err := s.q.HubEventExists(ctx, key); err != nil {
			return sent, err
		} else if done {
			continue
		}
		u, err := s.q.GetUser(ctx, id)
		if err != nil {
			continue
		}
		sc, err := s.activityScopeOf(ctx, u)
		if err != nil {
			slog.Warn("resumen de seguidos: no se pudo leer lo que sigue", "usuario", u.Handle, "error", err)
			continue
		}
		in := sc.in
		in.Source, in.Days, in.Limit = community.FeedFollowed, followDigestDays, 500
		items, _, err := s.com.Feed(ctx, in)
		if err != nil {
			slog.Warn("resumen de seguidos: no se pudo leer la actividad", "usuario", u.Handle, "error", err)
			continue
		}
		var lines []notify.FollowLine
		var news []notify.FollowNews
		var named []uuid.UUID // todo proyecto que el texto nombra: quien lea el aviso tiene que alcanzarlos todos
		lands := 0
		for _, it := range items {
			if it.Kind != community.ItemWork && it.Kind != community.ItemProject && it.Kind != community.ItemAnnounce && it.Kind != community.ItemRelease {
				continue
			}
			p := sc.projects[it.ProjectID]
			o := s.orgName(ctx, &sc, p.OrgID)
			name := ui.FullName(o.Slug, p.Slug)
			if it.Kind == community.ItemWork {
				lines = append(lines, notify.FollowLine{Project: name, Task: it.Task, Lands: it.Lands, Reverted: it.Reverted, Agents: it.Agents})
				lands += it.Lands
			} else {
				news = append(news, notify.FollowNews{Project: name, Announcement: it.Kind == community.ItemAnnounce, Topic: it.Topic, Version: it.Tag})
			}
			named = append(named, p.ID)
		}
		ev := notify.Event{Kind: notify.KindFollowDigest, Key: key, Title: "sin novedades"}
		if len(lines)+len(news) > 0 {
			var title, body string
			if len(lines) > 0 {
				title, body = notify.FollowDigestText(lands, len(lines), lines)
			}
			ev.Title, ev.Body = notify.FollowDigestWithNews(title, body, news)
			ev.Targets = []uuid.UUID{id}
			ev.Href = "/actividad?fuente=seguidos"
			ev.Data = map[string]any{"lands": lands, "tareas": len(lines), "semana": strconv.Itoa(year) + "-W" + strconv.Itoa(week), "proyectos": named}
		}
		fresh, err := hub.Publish(ctx, ev)
		if err != nil {
			return sent, err
		}
		if fresh && len(lines)+len(news) > 0 {
			sent++
		}
	}
	return sent, nil
}
