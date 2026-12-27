package live

// Avisos de las reversiones retenidas: lo que el verificador sospecha y deja a una persona (jigd.Held).

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"jighub/internal/enclaro"
	"jighub/internal/jigd"
	"jighub/internal/notify"
	"jighub/internal/store"
)

// heldNotices avisa una vez de cada cambio retenido que sigue en rojo y cierra los avisos de los demás. Solo vuelve a mirar
// cuando cambia cuáles son o si algo falló.
func (w *Watcher) heldNotices(ctx context.Context, p store.Project, st *projState, held []jigd.Held) (failed error) {
	var open []jigd.Held
	var keep []string
	for _, h := range held {
		if h.StillRed {
			open, keep = append(open, h), append(keep, heldSubject(h))
		}
	}
	sig := strings.Join(keep, ",")
	if st.held != nil && *st.held == sig {
		return nil
	}
	for _, h := range open {
		n := "@" + strconv.FormatUint(h.Tx, 10)
		human := ""
		if rec, err := w.Q.GetTrunkRecord(ctx, store.GetTrunkRecordParams{ProjectID: p.ID, Tx: int64(h.Tx)}); err == nil && rec.Human != nil {
			human = *rec.Human
		}
		body := "El verificador sospecha de este cambio y no lo revierte solo."
		if len(h.Tests) > 0 {
			body += " Falla: " + strings.Join(h.Tests, ", ")
		}
		if err := w.Hub.HeldRevert(ctx, notify.Event{
			Project: p, OrgSlug: w.orgSlug(p), Tx: h.Tx, Actor: h.Agent, Subject: heldSubject(h),
			Title: heldTitle(h, n, w.fullName(p)), Body: short(body, 280), Href: w.base(p) + "/verificacion#retenido-" + strconv.FormatUint(h.Tx, 10),
		}, human); err != nil {
			failed = errors.Join(failed, fmt.Errorf("aviso de %s sin revertir: %w", n, err)) // idioma: no: registro
		}
	}
	if err := w.Hub.ResolveHeldExcept(ctx, p, keep); err != nil {
		failed = errors.Join(failed, fmt.Errorf("avisos de reversiones retenidas sin cerrar: %w", err)) // idioma: no: registro
	}
	if failed == nil {
		st.held = &sig
	}
	return failed
}

// heldSubject es otro cuando lo ya revertido vuelve: el aviso de antes de revertirlo no vale y este se manda.
func heldSubject(h jigd.Held) string {
	if h.RevertedBy == 0 {
		return notify.HeldSubject(h.Tx)
	}
	return notify.HeldSubject(h.Tx) + " por @" + strconv.FormatUint(h.BackBy, 10)
}

// heldTitle va sin rutas: el aviso sale también por correo.
func heldTitle(h jigd.Held, n, project string) string {
	if back := enclaro.Volvio(h.RevertedBy, h.BackBy, nil, nil); back != "" {
		return n + " de " + project + " " + back
	}
	return n + " sin revertir en " + project + ": decide si se deshace"
}
