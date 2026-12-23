// Package hechos apunta en la actividad de un proyecto lo que alguien hizo fuera del código (publicarlo, archivarlo,
// renombrarlo, derivarlo, encender su sitio, borrar una página de la wiki…), venga de la web, de `jh`, de la API o de MCP:
// quién fue y, si fue un agente, qué persona responde por él.
//
// Va a la tabla `events` (la de GET …/events), sin avisos. En la tabla no se guarda el nombre de nadie, solo la cuenta, que se
// resuelve al leer; tampoco títulos ni texto escrito por alguien. Solo lo ven los miembros del proyecto. Lo mismo sale por los
// webhooks (Sacar).
package hechos

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/url"
	"slices"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// Clases de `events` que anota este paquete. Son también su nombre público en GET …/events.
const (
	Visibility       = "project.visibility"
	Archived         = "project.archived"
	Reopened         = "project.reopened"
	Renamed          = "project.renamed"
	Forked           = "project.forked"
	SiteEnabled      = "site.enabled"
	SiteDisabled     = "site.disabled"
	WikiDeleted      = "wiki.deleted"
	WikiRestored     = "wiki.restored"
	BoardPublished   = "board.published"
	BoardUnpublished = "board.unpublished"
)

// Lo que sale por los webhooks y no se enseña en la actividad de la web.
const (
	WikiCreated = "wiki.created"
	WikiEdited  = "wiki.edited"
	// Se escribe o se borra una nota de postmortem de un incidente (NotaDeIncidente).
	IncidentNoteAdded   = "incident.note_added"
	IncidentNoteDeleted = "incident.note_deleted"
	// Derived es el aviso al original de que lo derivaron; webhooks.Bridge decide si la copia se puede contar.
	Derived = "project.derived"
)

// Kinds son todas.
var Kinds = []string{Visibility, Archived, Reopened, Renamed, Forked, SiteEnabled, SiteDisabled, WikiDeleted, WikiRestored, BoardPublished, BoardUnpublished}

// Quiet son los que se apuntan para GET …/events (un agente los espera allí) y no salen en la actividad: cada guardado de la
// wiki la llenaría, y las notas de un incidente se leen en él.
var Quiet = []string{WikiCreated, WikiEdited, IncidentNoteAdded, IncidentNoteDeleted}

// Is dice si una clase de `events` es de este paquete.
func Is(kind string) bool { return slices.Contains(Kinds, kind) || slices.Contains(Quiet, kind) }

// VisibilityName dice una visibilidad en la frase «de … a …».
func VisibilityName(v string) string {
	switch v {
	case authz.VisPrivate:
		return "privado"
	case authz.VisInternal:
		return "interno"
	case authz.VisPublic:
		return "público"
	}
	return v
}

// Title es la frase de un hecho, sin nombres de cuentas.
func Title(kind string, data map[string]any) string {
	str := func(k string) string { s, _ := data[k].(string); return s }
	switch kind {
	case Visibility:
		if str("from") == "" { // nació así
			return "El proyecto nació " + VisibilityName(str("to"))
		}
		return fmt.Sprintf("El proyecto pasó de %s a %s", VisibilityName(str("from")), VisibilityName(str("to")))
	case Archived:
		return "Se archivó el proyecto"
	case Reopened:
		return "Se reabrió el proyecto"
	case Renamed:
		return fmt.Sprintf("La dirección del proyecto pasó de «%s» a «%s»", str("from"), str("to"))
	case Forked:
		return "El proyecto nació como derivado de otro"
	case SiteEnabled:
		return "Se encendió el sitio web"
	case SiteDisabled:
		return "Se apagó el sitio web"
	case WikiCreated:
		return "Se creó una página de la wiki"
	case WikiEdited:
		return "Se editó una página de la wiki"
	case WikiDeleted:
		return "Se borró una página de la wiki"
	case WikiRestored:
		return "Se recuperó una página de la wiki"
	case IncidentNoteAdded:
		return "Se anotó algo en un incidente"
	case IncidentNoteDeleted:
		return "Se borró una nota de un incidente"
	case BoardPublished:
		return fmt.Sprintf("Se hizo público el tablero #%v de la organización", data["number"])
	case BoardUnpublished:
		return fmt.Sprintf("El tablero #%v de la organización dejó de ser público", data["number"])
	}
	return kind
}

// Salida saca de jighub algo ya ocurrido en p (los webhooks). actor es el nombre de quien lo hizo y data trae, si fue un
// agente, `agent` y `responsible` (la persona que responde por él).
type Salida func(ctx context.Context, p store.Project, kind, actor string, data map[string]any)

var salida atomic.Pointer[Salida]

// AlSalir la pone quien arma el servidor.
func AlSalir(f Salida) { salida.Store(&f) }

// Sacar entrega a la salida algo ocurrido sin apuntarlo en la actividad; Anotar ya lo llama.
func Sacar(ctx context.Context, q store.Querier, p store.Project, kind string, by authz.Actor, data map[string]any) {
	f := salida.Load()
	if f == nil || *f == nil {
		return
	}
	out := map[string]any{}
	for k, v := range data {
		out[k] = v
	}
	if by.Kind == "agent" {
		out["agent"] = by.Handle
		if id := Responsible(ctx, q, by); id != nil {
			if u, err := q.GetUser(ctx, *id); err == nil {
				out["responsible"] = u.Handle
			}
		}
	}
	(*f)(ctx, p, kind, by.Handle, out)
}

// Responsible es la persona que responde por quien actúa, si es un agente: la del token o, sin ella, la de su cuenta.
func Responsible(ctx context.Context, q store.Querier, by authz.Actor) *uuid.UUID {
	if by.Kind != "agent" {
		return nil
	}
	if by.Token != nil && by.Token.Responsible != nil {
		return by.Token.Responsible
	}
	u, err := q.GetUser(ctx, by.ID)
	if err != nil {
		return nil
	}
	return u.ResponsibleUserID
}

// Anotar apunta un hecho ya ocurrido en la actividad de p. Se llama después del cambio; nunca falla hacia quien lo hizo.
func Anotar(ctx context.Context, q store.Querier, p store.Project, kind string, by authz.Actor, data map[string]any) {
	ctx, cancel := context.WithTimeout(rls.WithOrg(context.WithoutCancel(ctx), p.OrgID), 30*time.Second)
	defer cancel()
	Apuntar(ctx, q, p, kind, by, data)
	Sacar(ctx, q, p, kind, by, data)
}

// NotaDeIncidente apunta y saca que se escribió o se borró una nota de un incidente: el número del incidente y el de la nota,
// nunca el texto.
func NotaDeIncidente(ctx context.Context, q store.Querier, p store.Project, kind string, by authz.Actor, incident, note int64) {
	NotaDeIncidenteDeTronco(ctx, q, p, kind, by, "", incident, note)
}

// NotaDeIncidenteDeTronco es NotaDeIncidente para el de un tronco (vacío: principal): lleva `trunk` y apunta al tronco,
// porque el de otro tronco no tiene página de incidente.
func NotaDeIncidenteDeTronco(ctx context.Context, q store.Querier, p store.Project, kind string, by authz.Actor, trunk string, incident, note int64) {
	ctx, cancel := context.WithTimeout(rls.WithOrg(context.WithoutCancel(ctx), p.OrgID), 30*time.Second)
	defer cancel()
	id := strconv.FormatInt(incident, 10)
	path, data := "/incidentes/"+id, map[string]any{"id": id, "note_id": note}
	if trunk != "" {
		path, data["trunk"] = "/troncos?tronco="+url.QueryEscape(trunk)+"#incidente-"+id, trunk
	}
	out := maps.Clone(data)
	out["path"] = path
	Apuntar(ctx, q, p, kind, by, out)
	Sacar(ctx, q, p, kind, by, data)
}

// Apuntar es Anotar sin sacarlo por los webhooks: para quien decide aparte qué sale.
func Apuntar(ctx context.Context, q store.Querier, p store.Project, kind string, by authz.Actor, data map[string]any) {
	ctx, cancel := context.WithTimeout(rls.WithOrg(context.WithoutCancel(ctx), p.OrgID), 30*time.Second)
	defer cancel()
	out := map[string]any{}
	for k, v := range data {
		out[k] = v
	}
	if !by.IsAnonymous() {
		out["actor_id"] = by.ID.String()
	}
	if who := Responsible(ctx, q, by); who != nil {
		out["responsible_id"] = who.String()
	}
	raw, err := json.Marshal(out)
	if err == nil {
		pid := p.ID
		_, err = q.InsertHubEvent(ctx, store.InsertHubEventParams{ProjectID: &pid, Kind: kind, Title: Title(kind, out), Data: raw,
			DedupeKey: "hecho:" + uuid.NewString()})
	}
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		slog.WarnContext(ctx, "actividad: no se pudo anotar", "tipo", kind, "proyecto", p.Slug, "error", err)
	}
}
