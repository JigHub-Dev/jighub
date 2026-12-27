package live

// Incidentes y reversiones de los troncos que no son el principal (los del principal salen por verifyEvents). Se avisa de los de
// un tronco que se conserva (los de versión) y, en cualquiera, de los incidentes `frozen`: el verificador no revierte en un tronco
// congelado y espera a una persona. Lo de un tronco de propuesta se le cuenta a su autora (proposals/avisos_falla.go).

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"jighub/internal/jigd"
	"jighub/internal/notify"
	"jighub/internal/store"
	"jighub/internal/textos"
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
func (w *Watcher) trunkEvents(ctx context.Context, p store.Project, st *projState, trunks []jigd.TrunkInfo) error {
	on, err := w.JD.FreezeWindows(ctx)
	if err != nil {
		return err
	}
	var failed error
	open := map[string]*jigd.Incident{}
	reverts := map[string][]jigd.Revert{}
	read := map[string]jigd.VerifyFull{}
	for _, t := range trunks {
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
	if st.trunkClosed == nil {
		st.trunkClosed = map[string]bool{}
	}
	for _, t := range trunks {
		// Los de propuesta no mandan incidentes a la cola.
		if w.OnTrunkClosed == nil || t.Name == jigd.Principal || !t.IsClosed() || st.trunkClosed[t.Name] || strings.HasPrefix(t.Name, "propuesta/") {
			continue
		}
		if err := w.OnTrunkClosed(ctx, p, t.Name); err != nil {
			failed = errors.Join(failed, fmt.Errorf("tronco %s cerrado sin recoger: %w", t.Name, err)) // idioma: no (registro)
			continue
		}
		st.trunkClosed[t.Name] = true
	}
	for trunk, id := range st.trunkIncident {
		if in := open[trunk]; in != nil && in.ID == id {
			continue
		}
		if err := w.closeIncident(ctx, p, trunk, id); err != nil {
			failed = errors.Join(failed, err)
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
		where := textos.EntregaATroncoDe.T(ctx, w.fullName(p), trunk) // sin lengua en ctx: el aviso se guarda en el de la instalación
		title := textos.EntregaAIncidenteEn.T(ctx, where)
		if in.Reason == reasonFrozenIncident {
			title = frozenTitle(ctx, where)
		}
		if _, err := w.Hub.Publish(ctx, notify.Event{
			Project: p, OrgSlug: w.orgSlug(p), Kind: notify.KindIncident, Actor: actor, Task: task, Subject: trunkSubject(trunk, in.ID),
			Title: title, Body: short(in.Summary, 280),
			Href: trunkIncidentHref(w.base(p), trunk, in.ID),
			Data: map[string]any{"human": "", "tests": in.Tests, "suspects": in.Suspects, "trunk": trunk},
			Key:  fmt.Sprintf("incidente:%s:%s:%d", p.ID, trunk, in.ID),
		}); err != nil {
			return fmt.Errorf("incidente del tronco %s: %w", trunk, err) // idioma: no (registro)
		}
	}
	for trunk, list := range reverts {
		failed = errors.Join(failed, w.revertNotices(ctx, p, st, trunk, list))
	}
	st.trunksRead = true
	if !st.incSet { // el verificador lo esperaba para cerrar lo que terminó antes de este arranque
		st.owe |= readVerify
	}
	failed = errors.Join(failed, w.versionRuns(ctx, p, st, read))
	// Después de los avisos, como OnVerify.
	if w.OnTrunkVerify != nil {
		for trunk, v := range read {
			failed = errors.Join(failed, w.OnTrunkVerify(ctx, p, trunk, v))
		}
	}
	return failed
}

func frozenTitle(ctx context.Context, where string) string {
	return textos.EntregaAFrenaReversion.T(ctx, where)
}

// versionRuns avisa de las corridas nuevas del verificador en los troncos de versión que se conservan.
func (w *Watcher) versionRuns(ctx context.Context, p store.Project, st *projState, read map[string]jigd.VerifyFull) error {
	if w.OnVersionRun == nil || len(read) == 0 {
		return nil
	}
	s, err := w.seenOf(ctx, p, st)
	if err != nil {
		return err
	}
	for trunk, v := range read {
		run := v.LastRun
		mark := s.Trunks[trunk]
		after := mark.RunMs
		if after == 0 {
			after = s.AtMs
		}
		if run == nil || run.TimeMs <= after {
			continue
		}
		mark.RunMs = run.TimeMs
		s.mark(trunk, mark)
		w.OnVersionRun(ctx, p, trunk, run.OK, run.Scope, run.Tip, run.DurationMs)
	}
	return nil
}
