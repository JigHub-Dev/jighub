package webhooks

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/notify"
	"jighub/internal/store"
)

// Los eventos que se recogen con GET …/projects/{o}/{p}/events (para quien no puede recibir un webhook: un bot en la máquina de
// una persona) salen de la tabla `events`. Los del Hub ya están allí; los de la conversación, las versiones, la CI y el
// verificador los anota el Bridge aquí, haya o no webhooks. De estos no se guarda nada que alguien haya escrito (ni títulos ni
// cuerpos): solo números e identificadores. Quien quiere el texto lo pide por su ruta, con sus permisos de ese momento, y
// eliminar un texto no tiene que buscar otra copia.

// feedTypes son los tipos que el Bridge anota; su clase en `events` es el propio nombre del tipo.
var feedTypes = []string{VerifyGreen, VerifyRed, IssueOpened, IssueClosed, IssueReopened, CommentCreated,
	ProposalOpened, ProposalUpdated, ProposalMerged, ProposalClosed, ProposalReopened, ReleasePublished, CheckReported, Deployment}

// hubKinds son las clases del Hub que tienen un tipo público (TypeOfHubKind).
var hubKinds = []notify.Kind{notify.KindLand, notify.KindIncident, notify.KindIncidentClosed, notify.KindRevert, notify.KindConcern, notify.KindApproval, notify.KindHistory}

// OnlyInFeed dice si una clase de `events` la anotó el Bridge (no es del Hub).
func OnlyInFeed(kind string) bool { return slices.Contains(feedTypes, kind) }

// FeedOnlyKinds son las clases que solo anota el Bridge.
func FeedOnlyKinds() []string { return slices.Clone(feedTypes) }

// FeedKinds son las clases de `events` que se le pueden contar a quien pregunta. Una aprobación pendiente y los despliegues
// son de los miembros.
func FeedKinds(member bool) []string {
	var out []string
	for _, k := range feedTypes {
		if k != Deployment || member {
			out = append(out, k)
		}
	}
	for _, k := range hubKinds {
		if k != notify.KindApproval || member {
			out = append(out, string(k))
		}
	}
	return out
}

// TypeOfEventKind es el tipo público de una clase de `events`, sea del Hub o anotada por el Bridge.
func TypeOfEventKind(kind string) (string, bool) {
	if OnlyInFeed(kind) {
		return kind, true
	}
	return TypeOfHubKind(kind)
}

// feedData deja de `data` solo lo que no es texto de nadie. El título y el cuerpo nunca pasan; el motivo de cierre solo en un
// issue, donde es un valor fijo (el de una propuesta es de los miembros).
func feedData(typ string, d map[string]any) map[string]any {
	out := map[string]any{}
	for _, k := range []string{"number", "comment_id", "tx", "name", "state", "prerelease", "tip", "scope", "duration_ms", "kind"} {
		if v, ok := d[k]; ok {
			out[k] = v
		}
	}
	if typ == Deployment {
		for _, k := range []string{"id", "environment", "action", "rollback"} {
			if v, ok := d[k]; ok {
				out[k] = v
			}
		}
	}
	if typ == IssueClosed {
		if v, ok := d["reason"]; ok {
			out["reason"] = v
		}
	}
	if sub, ok := d["subject"].(map[string]any); ok {
		out["subject"] = map[string]any{"kind": sub["kind"], "key": sub["key"]}
	}
	return out
}

// record anota un evento para recogerlo. De quien lo hizo se guarda la cuenta, no el nombre (se resuelve al leer: una cuenta
// borrada sale con su nombre anónimo); de la dirección, la parte que va detrás del proyecto (se rearma al leer, aunque cambie de
// nombre). Como Emit, nunca falla hacia quien emite.
func (b Bridge) record(ctx context.Context, ev Event, actor *uuid.UUID, tx uint64) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	// El puente no trae la cuenta de quien publica una versión: se lee de ella, y así un bot puede saltarse lo suyo.
	if actor == nil && ev.Type == ReleasePublished {
		tag, _ := ev.Data["name"].(string)
		if r, err := b.S.q.GetRelease(ctx, store.GetReleaseParams{ProjectID: ev.Project.ID, Lower: tag}); err == nil {
			actor = r.CreatedByID
		}
	}
	data := feedData(ev.Type, ev.Data)
	if actor != nil {
		data["actor_id"] = actor.String()
	}
	link, _ := ev.Data["url"].(string)
	path, inside := strings.CutPrefix(link, b.S.ProjectURL(ev.Org, ev.Project, ""))
	switch {
	// El enlace de un check lo escribe la CI, aunque empiece como los nuestros: no se guarda nada de él.
	case ev.Type != CheckReported && inside && strings.HasPrefix(path, "/"):
		data["path"] = path
	case tx > 0:
		data["path"] = fmt.Sprintf("/cambio/%d", tx)
	}
	raw, err := json.Marshal(data)
	if err != nil {
		slog.Warn("eventos: no se pudo anotar", "tipo", ev.Type, "error", err)
		return
	}
	title := TypeLabel(ev.Type)
	if n, ok := data["number"]; ok {
		title += fmt.Sprintf(" #%v", n)
	}
	var at *int64
	if tx > 0 {
		v := int64(tx)
		at = &v
		title += fmt.Sprintf(" @%d", tx)
	}
	pid := ev.Project.ID
	if _, err := b.S.q.InsertHubEvent(ctx, store.InsertHubEventParams{ProjectID: &pid, Kind: ev.Type, Tx: at, Title: title, Data: raw,
		DedupeKey: "feed:" + uuid.NewString()}); err != nil {
		slog.Warn("eventos: no se pudo anotar", "tipo", ev.Type, "proyecto", ev.Project.Slug, "error", err)
	}
}

// txOf lee el @N que traen los datos de un evento (0 si no trae).
func txOf(v any) uint64 {
	switch n := v.(type) {
	case uint64:
		return n
	case int64:
		return uint64(max(n, 0))
	case int:
		return uint64(max(n, 0))
	case float64:
		return uint64(max(n, 0))
	}
	return 0
}
