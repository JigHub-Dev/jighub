package live

// Incidentes y reversiones de los troncos que no son el principal (los del principal salen por verifyEvents). Se avisa de los de
// un tronco que se conserva (los de versión) y, en cualquiera, de los incidentes `frozen`: el verificador no revierte en un tronco
// congelado y espera a una persona. Lo de un tronco de propuesta se le cuenta a su autora (proposals/avisos_falla.go).

import (
	"context"
	"fmt"
	"log/slog"
	"net/url"
	"strconv"
	"strings"

	"jighub/internal/jigd"
	"jighub/internal/notify"
	"jighub/internal/store"
)

const reasonFrozenIncident = "frozen"

func trunkSubject(trunk string, id int64) string {
	return "incidente " + strconv.FormatInt(id, 10) + " en " + trunk
}

// trunkIncidentHref es el tronco en la web; el fragmento dice de qué incidente habla a quien no puede abrirla (avisoref).
func trunkIncidentHref(base, trunk string, id int64) string {
	return base + "/troncos?tronco=" + url.QueryEscape(trunk) + "#incidente-" + strconv.FormatInt(id, 10)
}

// trunkSubjects son los asuntos abiertos que no hay que cerrar al arrancar.
func (st *projState) trunkSubjects() []string {
	var out []string
	for trunk, id := range st.trunkIncident {
		out = append(out, trunkSubject(trunk, id))
	}
	return out
}

// trunkEvents publica y cierra los incidentes de los troncos que no son el principal, y avisa de sus reversiones.
func (w *Watcher) trunkEvents(ctx context.Context, p store.Project, st *projState) error {
	on, err := w.JD.FreezeWindows(ctx)
	if err != nil {
		return err
	}
	trunks, err := w.JD.Trunks(ctx, p.JigdProject)
	if err != nil {
		return err
	}
	open := map[string]*jigd.Incident{}
	reverts := map[string][]jigd.Revert{}
	read := map[string]jigd.VerifyFull{}
	for _, t := range trunks.Trunks {
		if t.Name == jigd.Principal || t.IsClosed() {
			continue
		}
		// El que se conserva se lee siempre: una reversión cierra su incidente, o ni llega a abrirlo.
		kept := t.Keep && !strings.HasPrefix(t.Name, "propuesta/")
		if !kept && !(on && t.HasIncident()) {
			continue
		}
		v, err := w.JD.VerifyFull(jigd.WithTrunk(ctx, t.Name), p.JigdProject)
		if err != nil {
			return err
		}
		if v.Incident != nil && (kept || v.Incident.Reason == reasonFrozenIncident) {
			open[t.Name] = v.Incident
		}
		if kept {
			reverts[t.Name], read[t.Name] = v.Reverts, v
		}
	}
	if err := w.still(ctx, p); err != nil {
		return err
	}
	if st.trunkIncident == nil {
		st.trunkIncident = map[string]int64{}
	}
	for trunk, id := range st.trunkIncident {
		if in := open[trunk]; in != nil && in.ID == id {
			continue
		}
		if _, err := w.Hub.Publish(ctx, notify.Event{
			Project: p, OrgSlug: w.orgSlug(p), Kind: notify.KindIncidentClosed, Subject: trunkSubject(trunk, id), Resolves: notify.KindIncident,
			Title: "Incidente cerrado en " + w.fullName(p) + " (tronco " + trunk + ")", Href: trunkIncidentHref(w.base(p), trunk, id),
			Key: fmt.Sprintf("incidente-cerrado:%s:%s:%d", p.ID, trunk, id),
		}); err != nil {
			slog.Warn("vivo: incidente cerrado sin publicar", "proyecto", p.Slug, "tronco", trunk, "incidente", id, "error", err)
		} else {
			delete(st.trunkIncident, trunk)
		}
	}
	for trunk, in := range open {
		actor, task := "", ""
		if in.Responsible != nil {
			actor, task = in.Responsible.Agent, in.Responsible.Task
		}
		st.trunkIncident[trunk] = in.ID
		where := w.fullName(p) + " (tronco " + trunk + ")"
		title := "Incidente abierto en " + where
		if in.Reason == reasonFrozenIncident {
			title = frozenTitle(where)
		}
		if _, err := w.Hub.Publish(ctx, notify.Event{
			Project: p, OrgSlug: w.orgSlug(p), Kind: notify.KindIncident, Actor: actor, Task: task, Subject: trunkSubject(trunk, in.ID),
			Title: title, Body: short(in.Summary, 280),
			Href: trunkIncidentHref(w.base(p), trunk, in.ID),
			Data: map[string]any{"human": "", "tests": in.Tests, "suspects": in.Suspects, "trunk": trunk},
			Key:  fmt.Sprintf("incidente:%s:%s:%d", p.ID, trunk, in.ID),
		}); err != nil {
			return fmt.Errorf("incidente del tronco %s: %w", trunk, err)
		}
	}
	for trunk, list := range reverts {
		w.revertNotices(ctx, p, st, trunk, list)
	}
	st.trunksRead = true
	// Después de los avisos, como OnVerify.
	if w.OnTrunkVerify != nil {
		for trunk, v := range read {
			w.OnTrunkVerify(ctx, p, trunk, v)
		}
	}
	return nil
}

func frozenTitle(where string) string {
	return "Una congelación frena la reversión en " + where + ": espera a una persona"
}
