package notify

// Un cambio que el verificador sospecha y no revierte solo espera a que alguien lo decida. No es un evento (no se revirtió nada:
// no sale por webhook ni en la actividad): el aviso es de la clase de las reversiones, con sus preferencias.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"

	"jighub/internal/store"
)

// HeldSubject es el asunto del aviso de la reversión retenida de @tx. No choca con el de una reversión hecha («@12»).
func HeldSubject(tx uint64) string { return "retenida @" + strconv.FormatUint(tx, 10) }

// HeldRevert deja un aviso por persona a quien puede decidir y a quien responde por quien entró el cambio (ev.Actor, ev.Tx). Se
// puede repetir: quien ya lo tiene, aunque lo diera por hecho, no recibe otro.
func (h *Hub) HeldRevert(ctx context.Context, ev Event, human string) error {
	ev.Kind, ev.Data = KindRevert, map[string]any{"human": human}
	who, err := h.who(ctx, ev)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(map[string]any{"subject": ev.Subject, "retenida": true})
	if err != nil {
		return err
	}
	pid, tx := ev.Project.ID, int64(ev.Tx)
	readers, actorOf := NewReader(h.q), h.answersFor(ctx, ev.Project, ev.Actor)
	var failed []error
	for _, u := range slices.Concat(who.Approvers, who.Responsible) {
		if ok, err := readers.UserSees(ctx, u, string(ev.Kind), pid); err != nil {
			failed = append(failed, fmt.Errorf("permiso de %s: %w", u, err)) // idioma: no
			continue
		} else if !ok || h.muted(ctx, u, ev.Actor, actorOf) {
			continue
		}
		// El candado hace que el mirar y el escribir vayan juntos: quien está en las dos listas recibe uno solo.
		err := h.atomically(ctx, func(ctx context.Context, q store.Querier) error {
			if h.pool != nil {
				if err := q.LockNotices(ctx, u.String()); err != nil {
					return err
				}
			}
			has, err := q.HeldRevertNoticeExists(ctx, store.HeldRevertNoticeExistsParams{UserID: u, ProjectID: &pid, Kind: string(ev.Kind), Subject: ev.Subject})
			if err != nil || has {
				return err
			}
			_, err = q.InsertNotification(ctx, store.InsertNotificationParams{UserID: u, ProjectID: &pid, Kind: string(ev.Kind),
				Urgency: string(Immediate), Subject: ev.Subject, Title: ev.Title, Body: ev.Body, Href: ev.Href, Tx: &tx, Detail: raw})
			return err
		})
		if err != nil {
			failed = append(failed, err)
		}
	}
	return errors.Join(failed...)
}

// ResolveHeldExcept cierra los avisos de reversiones retenidas cuyo asunto no está en keep: ya se decidió o el tronco volvió a
// verde. No toca los de las reversiones hechas.
func (h *Hub) ResolveHeldExcept(ctx context.Context, p store.Project, keep []string) error {
	if keep == nil {
		keep = []string{}
	}
	pid := p.ID
	return h.q.ResolveHeldRevertNotices(ctx, store.ResolveHeldRevertNoticesParams{ProjectID: &pid, Kind: string(KindRevert), Subjects: keep})
}
