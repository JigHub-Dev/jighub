package live

// El cierre de un incidente, del principal ("") o de otro tronco, y el de los que terminaron sin que ningún proceso lo publicara.

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"jighub/internal/notify"
	"jighub/internal/store"
)

// closeIncident publica el cierre de un incidente y cierra sus avisos. La Key lo hace una sola vez.
func (w *Watcher) closeIncident(ctx context.Context, p store.Project, trunk string, id int64) error {
	ev := notify.Event{
		Project: p, OrgSlug: w.orgSlug(p), Kind: notify.KindIncidentClosed, Subject: "incidente " + strconv.FormatInt(id, 10),
		Resolves: notify.KindIncident, Title: "Incidente cerrado en " + w.fullName(p), Href: w.base(p) + "/incidentes/" + strconv.FormatInt(id, 10), // idioma: no (aviso a varias personas y webhooks)
		Key: fmt.Sprintf("incidente-cerrado:%s:%d", p.ID, id),
	}
	if trunk != "" {
		ev.Subject, ev.Title = trunkSubject(trunk, id), ev.Title+" (tronco "+trunk+")" // idioma: no (aviso a varias personas)
		ev.Href, ev.Data = trunkIncidentHref(w.base(p), trunk, id), map[string]any{"trunk": trunk}
		ev.Key = fmt.Sprintf("incidente-cerrado:%s:%s:%d", p.ID, trunk, id)
	}
	if _, err := w.Hub.Publish(ctx, ev); err != nil {
		return fmt.Errorf("%s cerrado sin publicar: %w", ev.Subject, err) // idioma: no (registro)
	}
	return nil
}

// closeLostIncidents publica el cierre de los incidentes avisados que ya no están abiertos y se quedaron sin él (un reinicio
// con el incidente abierto); open son los asuntos que siguen abiertos.
func (w *Watcher) closeLostIncidents(ctx context.Context, p store.Project, open []string) (failed error) {
	left, err := w.Q.ListIncidentsLeftOpen(ctx, &p.ID)
	if err != nil {
		return fmt.Errorf("incidentes sin cierre: %w", err) // idioma: no (registro)
	}
	for _, subject := range left {
		rest, ok := strings.CutPrefix(subject, "incidente ") // idioma: no (clave del asunto)
		if !ok || slices.Contains(open, subject) {
			continue
		}
		number, trunk, _ := strings.Cut(rest, " en ") // idioma: no (clave del asunto)
		if id, err := strconv.ParseInt(number, 10, 64); err == nil {
			failed = errors.Join(failed, w.closeIncident(ctx, p, trunk, id))
		}
	}
	return failed
}
