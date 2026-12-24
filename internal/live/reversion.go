package live

// Avisos de lo que revirtió el verificador, en principal (verifyEvents) y en los troncos que se conservan (trunkEvents).

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"jighub/internal/jigd"
	"jighub/internal/mensaje"
	"jighub/internal/notify"
	"jighub/internal/store"
	"jighub/internal/web/ui"
)

// trunkTx es un @N con su tronco ("" es principal): cada tronco numera los suyos.
type trunkTx struct {
	trunk string
	tx    uint64
}

// String lo escribe como jig: «@12», o «v1@12» fuera de principal.
func (t trunkTx) String() string { return t.trunk + "@" + strconv.FormatUint(t.tx, 10) }

// revertNotices avisa de cada reversión del verificador en un tronco ("" es principal) a quien responde por el agente autor. La
// Key lo hace una sola vez, también tras reiniciar.
func (w *Watcher) revertNotices(ctx context.Context, p store.Project, st *projState, trunk string, reverts []jigd.Revert) (failed error) {
	read := jigd.WithTrunk(ctx, trunk)
	for _, r := range reverts {
		// Una reversión de hace más de un día, vista por primera vez, es historia, no una novedad que avisar.
		if time.Since(time.UnixMilli(r.TimeMs)) > 24*time.Hour {
			continue
		}
		// El aviso dice «el servidor revirtió»: lo que alguien pidió revertir no se le atribuye.
		revert := trunkTx{trunk, r.RevertTx}
		mine, known := w.serverReverted(read, p, st, revert)
		if !known {
			failed = errors.Join(failed, fmt.Errorf("no se pudo leer la reversión %s", revert))
		}
		if !mine {
			continue
		}
		ref := trunkTx{trunk, r.Tx}.String()
		tx := r.RevertTx
		href := w.base(p) + "/cambio/" + strconv.FormatUint(r.RevertTx, 10)
		key := fmt.Sprintf("reversion:%s:%d", p.ID, r.RevertTx)
		data := map[string]any{"revierte": r.Tx, "recuperar": r.Recover, "responsible": w.responsibleOf(read, p, r.Tx), "repair": st.covered[revert]}
		if trunk != "" {
			// events.tx y «Para mirar» son del principal: el mismo número en otro tronco es otro cambio, que ni se enseña como ese
			// ni tiene página de cambio.
			tx = 0
			href = ui.TrunkChangeHref(w.base(p), trunk, r.RevertTx)
			key = fmt.Sprintf("reversion:%s:%s:%d", p.ID, trunk, r.RevertTx)
			data["trunk"], data["revert_tx"] = trunk, r.RevertTx
		}
		ok, err := w.Hub.Publish(ctx, notify.Event{
			Project: p, OrgSlug: w.orgSlug(p), Kind: notify.KindRevert, Tx: tx, Actor: r.Agent, Subject: ref,
			Title: "El servidor revirtió " + ref + " en " + w.fullName(p), Body: short(w.removedText(read, p, st, revert)+mensaje.Titulo(r.Motive)+"\n"+r.Summary, 400),
			Href: href, Data: data, Key: key,
		})
		failed = errors.Join(failed, err)
		// Los resúmenes por tarea solo cuentan lands del principal.
		if ok && trunk == "" {
			if rec, err := w.Q.GetTrunkRecord(ctx, store.GetTrunkRecordParams{ProjectID: p.ID, Tx: int64(r.Tx)}); err == nil {
				w.Hub.MarkRevertedInDigests(ctx, p, rec.Task, rec.Agent)
			}
		}
	}
	return failed
}

// removedText dice cuántos archivos quitó la reversión, para su aviso (jig la entra aunque sean muchos); «» si no quitó ninguno
// o no se pudo leer, y entonces se vuelve a preguntar. Se lee una vez, con ctx en su tronco.
func (w *Watcher) removedText(ctx context.Context, p store.Project, st *projState, revert trunkTx) string {
	n, known := st.removed[revert]
	if !known {
		diff, err := w.JD.DiffStat(ctx, p.JigdProject, revert.tx)
		if err != nil {
			return ""
		}
		for _, f := range diff.Files {
			if f.Op == "delete" && f.Note != "carpeta vacía" {
				n++
			}
		}
		if st.removed == nil {
			st.removed = map[trunkTx]int{}
		}
		st.removed[revert] = n
	}
	switch n {
	case 0:
		return ""
	case 1:
		return "La reversión quitó 1 archivo.\n"
	}
	return fmt.Sprintf("La reversión quitó %d archivos.\n", n)
}

// serverReverted dice si la reversión la hizo el verificador y no alguien que la pidió; se pregunta una vez, con ctx en su
// tronco. known falso: no se pudo leer y se vuelve a preguntar en la próxima lectura.
func (w *Watcher) serverReverted(ctx context.Context, p store.Project, st *projState, revert trunkTx) (mine, known bool) {
	if mine, known = st.byVerifier[revert]; known {
		return mine, true
	}
	show, err := w.JD.Show(ctx, p.JigdProject, revert.tx)
	if err != nil {
		return false, false
	}
	if st.byVerifier == nil {
		st.byVerifier = map[trunkTx]bool{}
	}
	st.byVerifier[revert] = show.ByVerifier()
	return show.ByVerifier(), true
}
