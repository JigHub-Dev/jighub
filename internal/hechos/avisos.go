package hechos

// Cuando cambia quién puede ver algo, se avisa en la bandeja a quienes lo administran. El correo sale solo a quien encendió
// los inmediatos. No son eventos: ni webhooks ni GET …/events.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/notify"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// AvisarVisibilidad avisa de que p dejó de tener la visibilidad from (vacía si nació así) y tiene la suya de ahora.
func AvisarVisibilidad(ctx context.Context, q store.Querier, p store.Project, by authz.Actor, from string) {
	why := ""
	if by.IsAnonymous() {
		why = "Cambió porque su original dejó de ser público."
	}
	avisarProyecto(ctx, q, p, by, "visibilidad", "ajustes", why, func(name string) string {
		if from == "" {
			return name + " nació " + VisibilityName(p.Visibility)
		}
		return fmt.Sprintf("%s pasó de %s a %s", name, VisibilityName(from), VisibilityName(p.Visibility))
	})
}

// AvisarSitio avisa de que el sitio de un proyecto público quedó a la vista de cualquiera, o se retiró. El de un proyecto que
// no es público lo ve quien ya veía el proyecto: no cambia quién ve nada.
func AvisarSitio(ctx context.Context, q store.Querier, p store.Project, by authz.Actor, on bool) {
	if p.Visibility != authz.VisPublic {
		return
	}
	avisarProyecto(ctx, q, p, by, "sitio", "ajustes/sitio", "", func(name string) string {
		if on {
			return "El sitio web de " + name + " quedó público"
		}
		return "El sitio web de " + name + " dejó de publicarse"
	})
}

// AvisarTablero avisa a las dueñas de la organización de que cambió quién ve un tablero. El aviso no lleva su título.
func AvisarTablero(ctx context.Context, q store.Querier, orgID uuid.UUID, number int, by authz.Actor, from, to string) {
	ctx, cancel := limpio(ctx, orgID)
	defer cancel()
	org, err := q.OrgByID(ctx, orgID)
	if err != nil {
		slog.WarnContext(ctx, "avisos: no se pudo avisar del tablero", "error", err)
		return
	}
	members, err := q.ListOrgMemberIDs(ctx, orgID)
	if err != nil {
		slog.WarnContext(ctx, "avisos: no se pudo avisar del tablero", "error", err)
		return
	}
	title := fmt.Sprintf("El tablero #%d de %s pasó de %s a %s", number, org.Slug, VisibilityName(from), VisibilityName(to))
	if from == "" {
		title = fmt.Sprintf("Se creó el tablero #%d de %s como %s", number, org.Slug, VisibilityName(to))
	}
	n := notice{subject: fmt.Sprintf("tablero:%s:%d", orgID, number), title: title, body: autor(ctx, q, by), href: fmt.Sprintf("/%s/tableros/%d", org.Slug, number)}
	for _, m := range members {
		if m.Role != "owner" || by.Token == nil && m.UserID == by.ID {
			continue
		}
		u, err := q.GetUser(ctx, m.UserID)
		if err != nil || u.Kind == "agent" || u.DisabledAt.Valid {
			continue
		}
		if err := n.put(ctx, q, m.UserID, nil); err != nil {
			slog.WarnContext(ctx, "avisos: no se pudo avisar del tablero", "error", err)
		}
	}
}

// limpio suelta la petición y la sesión de quien la hace: los permisos que se preguntan son los de otras personas.
func limpio(ctx context.Context, org uuid.UUID) (context.Context, context.CancelFunc) {
	ctx = authz.WithoutOrigin(authz.WithSession(context.WithoutCancel(ctx), nil))
	return context.WithTimeout(rls.WithOrg(ctx, org), 30*time.Second)
}

// autor dice quién lo hizo y, si fue un agente, quién responde por él.
func autor(ctx context.Context, q store.Querier, by authz.Actor) string {
	if by.IsAnonymous() {
		return ""
	}
	out := "Lo hizo @" + by.Handle
	if id := Responsible(ctx, q, by); id != nil {
		if u, err := q.GetUser(ctx, *id); err == nil {
			out += " (responde @" + u.Handle + ")"
		}
	}
	return out + "."
}

// avisarProyecto escribe el aviso a quienes administran p y lo pueden leer, salvo quien lo tiene en silencio. No se avisa a
// quien lo hizo en la web; con un token sí, que pudo ser un agente suyo.
func avisarProyecto(ctx context.Context, q store.Querier, p store.Project, by authz.Actor, subject, page, why string, title func(name string) string) {
	ctx, cancel := limpio(ctx, p.OrgID)
	defer cancel()
	warn := func(err error) {
		slog.WarnContext(ctx, "avisos: no se pudo avisar del cambio de visibilidad", "proyecto", p.Slug, "error", err)
	}
	org, err := q.OrgByID(ctx, p.OrgID)
	if err != nil {
		warn(err)
		return
	}
	// La fila entera: quien llama puede traer solo parte.
	full, err := q.GetProjectByID(ctx, p.ID)
	if err != nil {
		warn(err)
		return
	}
	ids, err := notify.Admins(ctx, q, authz.New(q), full)
	if err != nil {
		warn(err)
		return
	}
	name := org.Slug + "/" + full.Slug
	n := notice{subject: subject, title: title(name), body: strings.TrimSpace(why + " " + autor(ctx, q, by)), href: "/" + name + "/" + page}
	readers := notify.NewReader(q)
	for _, id := range ids {
		if by.Token == nil && id == by.ID {
			continue
		}
		level, err := q.GetSubscriptionLevel(ctx, store.GetSubscriptionLevelParams{UserID: id, ProjectID: full.ID})
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			warn(err)
			continue
		}
		if notify.Level(level) == notify.LevelSilent {
			continue
		}
		if ok, err := readers.UserSees(ctx, id, string(notify.KindVisibility), full.ID); err != nil || !ok {
			if err != nil {
				warn(err)
			}
			continue
		}
		if err := n.put(ctx, q, id, &full.ID); err != nil {
			warn(err)
		}
	}
}

// notice es lo que dice un aviso.
type notice struct{ subject, title, body, href string }

// put lo deja en la bandeja de una persona, sumado al del mismo asunto de la última hora si lo hay.
func (n notice) put(ctx context.Context, q store.Querier, user uuid.UUID, project *uuid.UUID) error {
	kind := string(notify.KindVisibility)
	if project != nil {
		_, err := q.BumpRecentNotification(ctx, store.BumpRecentNotificationParams{UserID: user, ProjectID: project, Kind: kind,
			Subject: n.subject, Title: n.title, Body: n.body, Href: n.href, Detail: []byte("{}")})
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
	}
	_, err := q.InsertNotification(ctx, store.InsertNotificationParams{UserID: user, ProjectID: project, Kind: kind,
		Urgency: string(notify.Immediate), Subject: n.subject, Title: n.title, Body: n.body, Href: n.href, Detail: []byte("{}")})
	return err
}
