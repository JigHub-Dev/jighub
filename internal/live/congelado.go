package live

// El verificador de jig tampoco revierte en un tronco congelado: abre un incidente `frozen` que espera a una persona. El del
// tronco principal sale en «Para mirar» como cualquier incidente; los de los demás troncos no se miraban, y se miran aquí.

import (
	"context"
	"fmt"
	"log/slog"
	"net/url"
	"strconv"

	"jighub/internal/jigd"
	"jighub/internal/notify"
	"jighub/internal/store"
)

const reasonFrozenIncident = "frozen"

func frozenSubject(trunk string, id int64) string {
	return "incidente " + strconv.FormatInt(id, 10) + " en " + trunk
}

// frozenSubjects son los asuntos abiertos que no hay que cerrar al arrancar.
func (st *projState) frozenSubjects() []string {
	var out []string
	for trunk, id := range st.frozen {
		out = append(out, frozenSubject(trunk, id))
	}
	return out
}

// frozenEvents publica y cierra los incidentes `frozen` de los troncos que no son el principal. Con un jigd que no aplica las
// ventanas no pide nada.
func (w *Watcher) frozenEvents(ctx context.Context, p store.Project, st *projState) error {
	on, err := w.JD.FreezeWindows(ctx)
	if err != nil {
		return err
	}
	st.frozenOn = on
	if !on {
		return nil
	}
	trunks, err := w.JD.Trunks(ctx, p.JigdProject)
	if err != nil {
		return err
	}
	open := map[string]*jigd.Incident{}
	for _, t := range trunks.Trunks {
		if t.Name == jigd.Principal || t.IsClosed() || !t.HasIncident() {
			continue
		}
		v, err := w.JD.VerifyFull(jigd.WithTrunk(ctx, t.Name), p.JigdProject)
		if err != nil {
			return err
		}
		if v.Incident != nil && v.Incident.Reason == reasonFrozenIncident {
			open[t.Name] = v.Incident
		}
	}
	if err := w.still(ctx, p); err != nil {
		return err
	}
	if st.frozen == nil {
		st.frozen = map[string]int64{}
	}
	for trunk, id := range st.frozen {
		if in := open[trunk]; in != nil && in.ID == id {
			continue
		}
		if _, err := w.Hub.Publish(ctx, notify.Event{
			Project: p, OrgSlug: w.orgSlug(p), Kind: notify.KindIncidentClosed, Subject: frozenSubject(trunk, id), Resolves: notify.KindIncident,
			Title: "Incidente cerrado en " + w.fullName(p) + " (tronco " + trunk + ")", Href: w.base(p) + "/troncos?tronco=" + url.QueryEscape(trunk),
			Key: fmt.Sprintf("incidente-cerrado:%s:%s:%d", p.ID, trunk, id),
		}); err != nil {
			slog.Warn("vivo: incidente cerrado sin publicar", "proyecto", p.Slug, "tronco", trunk, "incidente", id, "error", err)
		} else {
			delete(st.frozen, trunk)
		}
	}
	for trunk, in := range open {
		actor, task := "", ""
		if in.Responsible != nil {
			actor, task = in.Responsible.Agent, in.Responsible.Task
		}
		st.frozen[trunk] = in.ID
		if _, err := w.Hub.Publish(ctx, notify.Event{
			Project: p, OrgSlug: w.orgSlug(p), Kind: notify.KindIncident, Actor: actor, Task: task, Subject: frozenSubject(trunk, in.ID),
			Title: frozenTitle(w.fullName(p) + " (tronco " + trunk + ")"), Body: short(in.Summary, 280),
			Href: w.base(p) + "/troncos?tronco=" + url.QueryEscape(trunk),
			Data: map[string]any{"human": "", "tests": in.Tests, "suspects": in.Suspects, "trunk": trunk},
			Key:  fmt.Sprintf("incidente:%s:%s:%d", p.ID, trunk, in.ID),
		}); err != nil {
			return fmt.Errorf("incidente del tronco %s: %w", trunk, err)
		}
	}
	st.frozenRead = true
	return nil
}

func frozenTitle(where string) string {
	return "Una congelación frena la reversión en " + where + ": espera a una persona"
}
