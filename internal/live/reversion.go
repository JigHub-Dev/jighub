package live

// Avisos de lo que revirtió el verificador, en principal (verifyEvents) y en los troncos que se conservan (trunkEvents).

import (
	"context"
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
func (w *Watcher) revertNotices(ctx context.Context, p store.Project, st *projState, trunk string, reverts []jigd.Revert) {
	read := jigd.WithTrunk(ctx, trunk)
	for _, r := range reverts {
		// Una reversión de hace más de un día, vista por primera vez, es historia, no una novedad que avisar.
		if time.Since(time.UnixMilli(r.TimeMs)) > 24*time.Hour {
			continue
		}
		// El aviso dice «el servidor revirtió»: lo que alguien pidió revertir no se le atribuye.
		revert := trunkTx{trunk, r.RevertTx}
		mine, known := st.byVerifier[revert]
		if !known {
			show, err := w.JD.Show(read, p.JigdProject, r.RevertTx)
			if err != nil {
				continue // se vuelve a preguntar en la próxima lectura
			}
			if st.byVerifier == nil {
				st.byVerifier = map[trunkTx]bool{}
			}
			mine = show.ByVerifier()
			st.byVerifier[revert] = mine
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
		ok, _ := w.Hub.Publish(ctx, notify.Event{
			Project: p, OrgSlug: w.orgSlug(p), Kind: notify.KindRevert, Tx: tx, Actor: r.Agent, Subject: ref,
			Title: "El servidor revirtió " + ref + " en " + w.fullName(p), Body: short(mensaje.Titulo(r.Motive)+"\n"+r.Summary, 400),
			Href: href, Data: data, Key: key,
		})
		// Los resúmenes por tarea solo cuentan lands del principal.
		if ok && trunk == "" {
			if rec, err := w.Q.GetTrunkRecord(ctx, store.GetTrunkRecordParams{ProjectID: p.ID, Tx: int64(r.Tx)}); err == nil {
				w.Hub.MarkRevertedInDigests(ctx, p, rec.Task, rec.Agent)
			}
		}
	}
}
