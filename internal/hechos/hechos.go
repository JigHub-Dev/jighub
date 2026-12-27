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
	"log/slog"
	"maps"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// Clases de `events` que anota este paquete. Son también su nombre público en GET …/events.
const (
	Visibility   = "project.visibility"
	Archived     = "project.archived"
	Reopened     = "project.reopened"
	Renamed      = "project.renamed"
	Forked       = "project.forked"
	SiteEnabled  = "site.enabled"
	SiteDisabled = "site.disabled"
	WikiDeleted  = "wiki.deleted"
	WikiRestored = "wiki.restored"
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
var Kinds = []string{Visibility, Archived, Reopened, Renamed, Forked, SiteEnabled, SiteDisabled, WikiDeleted, WikiRestored}

// Quiet son los que se apuntan para GET …/events (un agente los espera allí) y no salen en la actividad: cada guardado de la
// wiki la llenaría, y las notas de un incidente se leen en él.
var Quiet = []string{WikiCreated, WikiEdited, IncidentNoteAdded, IncidentNoteDeleted}

// Is dice si una clase de `events` es de este paquete.
func Is(kind string) bool { return slices.Contains(Kinds, kind) || slices.Contains(Quiet, kind) }

// VisibilityName dice una visibilidad en la frase «de … a …».
func VisibilityName(v string) string { return visibilityName(textos.ProyectoBaseBEnEspanol, v) }

func visibilityName(ctx context.Context, v string) string {
	switch v {
	case authz.VisPrivate:
		return textos.ProyectoBaseBPrivado.T(ctx)
	case authz.VisInternal:
		return textos.ProyectoBaseBInterno.T(ctx)
	case authz.VisPublic:
		return textos.ProyectoBaseBPublico.T(ctx)
	}
	return v
}

// born son las frases de un proyecto que nació con una visibilidad.
var born = map[string]idioma.Texto{authz.VisPrivate: textos.ProyectoBaseBNacioPrivado,
	authz.VisInternal: textos.ProyectoBaseBNacioInterno, authz.VisPublic: textos.ProyectoBaseBNacioPublico}

// plain son los hechos cuya frase no lleva datos.
var plain = map[string]idioma.Texto{
	Archived: textos.ProyectoBaseBArchivado, Reopened: textos.ProyectoBaseBReabierto, Forked: textos.ProyectoBaseBNacioDerivado,
	SiteEnabled: textos.ProyectoBaseBSitioEncendido, SiteDisabled: textos.ProyectoBaseBSitioApagado,
	WikiCreated: textos.ProyectoBaseBWikiCreada, WikiEdited: textos.ProyectoBaseBWikiEditada,
	WikiDeleted: textos.ProyectoBaseBWikiBorrada, WikiRestored: textos.ProyectoBaseBWikiRecuperada,
	IncidentNoteAdded: textos.ProyectoBaseBNotaIncidente, IncidentNoteDeleted: textos.ProyectoBaseBNotaBorrada,
}

// Title es la frase de un hecho, sin nombres de cuentas. Es la que se guarda, en español; la web la pasa por Traducir.
func Title(kind string, data map[string]any) string {
	ctx := textos.ProyectoBaseBEnEspanol
	str := func(k string) string { s, _ := data[k].(string); return s }
	if t, ok := plain[kind]; ok {
		return t.T(ctx)
	}
	switch kind {
	case Visibility:
		if str("from") == "" { // nació así
			if t, ok := born[str("to")]; ok {
				return t.T(ctx)
			}
		}
		return textos.ProyectoBaseBPasoDe.T(ctx, VisibilityName(str("from")), VisibilityName(str("to")))
	case Renamed:
		return textos.ProyectoBaseBDireccion.T(ctx, str("from"), str("to"))
	}
	return kind
}

// storedTitles reconoce en lo guardado las frases con datos.
var storedTitles = []struct {
	re  *regexp.Regexp
	say func(ctx context.Context, m []string) string
}{
	{regexp.MustCompile(`^El proyecto pasó de (privado|interno|público) a (privado|interno|público)$`), func(ctx context.Context, m []string) string {
		name := func(es string) string {
			for _, v := range []string{authz.VisPrivate, authz.VisInternal, authz.VisPublic} {
				if VisibilityName(v) == es {
					return visibilityName(ctx, v)
				}
			}
			return es
		}
		return textos.ProyectoBaseBPasoDe.T(ctx, name(m[1]), name(m[2]))
	}},
	{regexp.MustCompile(`^La dirección del proyecto pasó de «(.*)» a «(.*)»$`), func(ctx context.Context, m []string) string {
		return textos.ProyectoBaseBDireccion.T(ctx, m[1], m[2])
	}},
}

// Traducir dice en el idioma de ctx una frase guardada por Title; otra cosa sale igual.
func Traducir(ctx context.Context, stored string) string {
	for _, known := range []map[string]idioma.Texto{plain, born} {
		for _, t := range known {
			if stored == t.En(idioma.ES) {
				return t.T(ctx)
			}
		}
	}
	for _, s := range storedTitles {
		if m := s.re.FindStringSubmatch(stored); m != nil {
			return s.say(ctx, m)
		}
	}
	return stored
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
