package web

import (
	"context"
	"log/slog"
	"slices"
	"strconv"
	"time"

	"github.com/google/uuid"

	"jighub/internal/callado"
	"jighub/internal/community"
	"jighub/internal/idioma"
	"jighub/internal/notify"
	"jighub/internal/store"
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
		visible, _, err := s.readableProjects(ctx, &u)
		if err != nil { // no se anota la semana: se reintenta
			slog.Warn("resumen de seguidos: no se pudo leer lo que sigue", "usuario", u.Handle, "error", err)
			continue
		}
		muted, err := callado.Projects(ctx, s.q, u.ID) // lo silenciado no entra en el resumen
		if err != nil {
			slog.Warn("resumen de seguidos: no se pudo leer lo silenciado", "usuario", u.Handle, "error", err)
			continue
		}
		visible = slices.DeleteFunc(slices.Clone(visible), func(p store.Project) bool { return muted[p.ID] })
		in, err := s.com.FollowScope(ctx, actorOf(&u), u.ID, visible, followDigestDays)
		if err != nil {
			slog.Warn("resumen de seguidos: no se pudo leer lo que sigue", "usuario", u.Handle, "error", err)
			continue
		}
		in.Limit = 500
		items, err := s.com.Feed(ctx, in)
		if err != nil {
			slog.Warn("resumen de seguidos: no se pudo leer lo que sigue", "usuario", u.Handle, "error", err)
			continue
		}
		projects := make(map[uuid.UUID]store.Project, len(visible))
		for _, p := range visible {
			projects[p.ID] = p
		}
		orgs := map[uuid.UUID]string{}
		var lines []notify.FollowLine
		var news []notify.FollowNews
		var named []uuid.UUID // todo proyecto que el texto nombra: quien lea el aviso tiene que alcanzarlos todos
		lands := 0
		for _, it := range items {
			p := projects[it.ProjectID]
			slug, known := orgs[p.OrgID]
			if !known {
				o, _ := s.q.GetOrg(ctx, p.OrgID)
				slug, orgs[p.OrgID] = o.Slug, o.Slug
			}
			name := ui.FullName(slug, p.Slug)
			if it.Kind == community.ItemWork {
				lines = append(lines, notify.FollowLine{Project: name, Task: it.Task, Lands: it.Lands, Reverted: it.Reverted, Agents: it.Agents})
				lands += it.Lands
			} else {
				news = append(news, notify.FollowNews{Project: name, Announcement: it.Kind == community.ItemAnnounce, Topic: it.Topic, Version: it.Tag})
			}
			named = append(named, p.ID)
		}
		ev := notify.Event{Kind: notify.KindFollowDigest, Key: key, Title: "sin novedades"} // idioma: no
		if len(lines)+len(news) > 0 {
			var title, body string
			suyo := idioma.Con(ctx, u.Language) // se guarda ya escrito: va en el idioma de quien lo recibe
			if len(lines) > 0 {
				title, body = notify.FollowDigestText(suyo, lands, len(lines), lines)
			}
			ev.Title, ev.Body = notify.FollowDigestWithNews(suyo, title, body, news)
			ev.Targets = []uuid.UUID{id}
			ev.Href = "/avisos"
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
