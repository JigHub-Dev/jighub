package hechos

// Cuando cambia quién puede ver algo, se avisa en la bandeja a quienes lo administran. El correo sale solo a quien encendió
// los inmediatos. No son eventos: ni webhooks ni GET …/events.

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/notify"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// AvisarVisibilidad avisa de que p dejó de tener la visibilidad from (vacía si nació así) y tiene la suya de ahora.
func AvisarVisibilidad(ctx context.Context, q store.Querier, p store.Project, by authz.Actor, from string) {
	var why idioma.Texto
	if by.IsAnonymous() {
		why = textos.EnjambreAgentesOriginalYaNo
	}
	avisarProyecto(ctx, q, p, by, "visibilidad", "ajustes", why, func(ctx context.Context, name string) string {
		if from == "" {
			return textos.EnjambreAgentesNacio.T(ctx, name, visibility(ctx, p.Visibility))
		}
		return textos.EnjambreAgentesPasoDe.T(ctx, name, visibility(ctx, from), visibility(ctx, p.Visibility))
	})
}

// AvisarSitio avisa de que el sitio de un proyecto público quedó a la vista de cualquiera, o se retiró. El de un proyecto que
// no es público lo ve quien ya veía el proyecto: no cambia quién ve nada.
func AvisarSitio(ctx context.Context, q store.Querier, p store.Project, by authz.Actor, on bool) {
	if p.Visibility != authz.VisPublic {
		return
	}
	avisarProyecto(ctx, q, p, by, "sitio", "ajustes/sitio", idioma.Texto{}, func(ctx context.Context, name string) string {
		if on {
			return textos.EnjambreAgentesSitioPublico.T(ctx, name)
		}
		return textos.EnjambreAgentesSitioFuera.T(ctx, name)
	})
}

// limpio suelta la petición y la sesión de quien la hace: los permisos que se preguntan son los de otras personas.
func limpio(ctx context.Context, org uuid.UUID) (context.Context, context.CancelFunc) {
	ctx = authz.WithoutOrigin(authz.WithSession(context.WithoutCancel(ctx), nil))
	return context.WithTimeout(rls.WithOrg(ctx, org), 30*time.Second)
}

// author es quién lo hizo y, si fue un agente, quién responde por él.
type author struct {
	known               bool
	handle, responsible string
}

func autor(ctx context.Context, q store.Querier, by authz.Actor) author {
	if by.IsAnonymous() {
		return author{}
	}
	out := author{known: true, handle: by.Handle}
	if id := Responsible(ctx, q, by); id != nil {
		if u, err := q.GetUser(ctx, *id); err == nil {
			out.responsible = u.Handle
		}
	}
	return out
}

func (a author) text(ctx context.Context) string {
	switch {
	case !a.known:
		return ""
	case a.responsible == "":
		return textos.EnjambreAgentesHizo.T(ctx, a.handle)
	}
	return textos.EnjambreAgentesHizoResponde.T(ctx, a.handle, a.responsible)
}

func visibility(ctx context.Context, v string) string {
	switch v {
	case authz.VisPrivate:
		return textos.EnjambreAgentesPrivado.T(ctx)
	case authz.VisInternal:
		return textos.EnjambreAgentesInterno.T(ctx)
	case authz.VisPublic:
		return textos.EnjambreAgentesPublico.T(ctx)
	}
	return v
}

// avisarProyecto escribe el aviso a quienes administran p y lo pueden leer, salvo quien lo tiene en silencio. No se avisa a
// quien lo hizo en la web; con un token sí, que pudo ser un agente suyo.
func avisarProyecto(ctx context.Context, q store.Querier, p store.Project, by authz.Actor, subject, page string, why idioma.Texto, title func(ctx context.Context, name string) string) {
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
	who := autor(ctx, q, by)
	n := notice{subject: subject, href: "/" + name + "/" + page, write: func(ctx context.Context) (string, string) {
		return title(ctx, name), strings.TrimSpace(why.T(ctx) + " " + who.text(ctx))
	}}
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
		u, err := q.GetUser(ctx, id)
		if err != nil {
			warn(err)
			continue
		}
		if err := n.put(ctx, q, id, u.Language, &full.ID); err != nil {
			warn(err)
		}
	}
}

// notice es un aviso: write escribe su título y su texto en el idioma de ctx.
type notice struct {
	subject, href string
	write         func(ctx context.Context) (title, body string)
}

// put lo deja en la bandeja de una persona, sumado al del mismo asunto de la última hora si lo hay.
func (n notice) put(ctx context.Context, q store.Querier, user uuid.UUID, language string, project *uuid.UUID) error {
	kind := string(notify.KindVisibility)
	title, body := n.write(idioma.Con(ctx, language))
	if project != nil {
		_, err := q.BumpRecentNotification(ctx, store.BumpRecentNotificationParams{UserID: user, ProjectID: project, Kind: kind,
			Subject: n.subject, Title: title, Body: body, Href: n.href, Detail: []byte("{}")})
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
	}
	_, err := q.InsertNotification(ctx, store.InsertNotificationParams{UserID: user, ProjectID: project, Kind: kind,
		Urgency: string(notify.Immediate), Subject: n.subject, Title: title, Body: body, Href: n.href, Detail: []byte("{}")})
	return err
}
