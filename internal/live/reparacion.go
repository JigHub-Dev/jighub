package live

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"jighub/internal/jigd"
	"jighub/internal/notify"
	"jighub/internal/store"
	"jighub/internal/web/ui"
)

// repairRetry es cada cuánto se vuelve a preguntar a un jigd que todavía no tiene avisos de reparación.
const repairRetry = 10 * time.Minute

// repairEvents lleva los avisos de reparación de jig a «Para mirar»: uno por aviso, que se avisa al nacer y otra vez al escalar;
// quién lo tiene y sus plazos se reescriben en el mismo aviso, sin volver a molestar. Deja en st.covered las reversiones que ya
// tienen aviso de reparación.
func (w *Watcher) repairEvents(ctx context.Context, p store.Project, st *projState) error {
	if time.Now().Before(st.noRepairsUntil) {
		return nil
	}
	nowMs, list, err := w.JD.RepairNotices(ctx, p.JigdProject)
	if err != nil {
		var je *jigd.Error
		if errors.As(err, &je) && je.Code == jigd.CodeOutdated {
			st.noRepairsUntil = time.Now().Add(repairRetry)
			return nil
		}
		return err
	}
	if err := w.still(ctx, p); err != nil {
		return err
	}
	var failed error
	open, covered := map[string]bool{}, map[trunkTx]bool{}
	for _, n := range list {
		open[n.ID] = true
		// El @N del aviso (events.tx, «Para mirar») es del principal: el mismo número en otro tronco es otro cambio, que ni se
		// enseña como ese ni cubre o cierra su reversión, solo las de su tronco.
		trunk, tx := noticeTrunk(n.ID), n.Tx
		// De lo que alguien revirtió a mano no se dice que rompió el tronco: puede que no rompiera nada.
		byHand := false
		if n.RevertTx != nil {
			mine, known := w.serverReverted(jigd.WithTrunk(ctx, trunk), p, st, trunkTx{trunk, *n.RevertTx})
			byHand = known && !mine
		}
		title, body := repairText(n, w.fullName(p), nowMs, byHand)
		// Este aviso sustituye al de la reversión del verificador: la cifra de lo que quitó va también aquí.
		if n.RevertTx != nil && !byHand {
			if removed := w.removedText(jigd.WithTrunk(ctx, trunk), p, st, trunkTx{trunk, *n.RevertTx}); removed != "" {
				body += " " + strings.TrimSpace(removed)
			}
		}
		if trunk != "" {
			tx = 0
		}
		if n.RevertTx != nil {
			covered[trunkTx{trunk, *n.RevertTx}] = true
		}
		data := map[string]any{"responsible": n.Author.Responsible.VerifiedID()}
		ev := notify.Event{
			Project: p, OrgSlug: w.orgSlug(p), Kind: notify.KindRepair, Tx: tx, Actor: n.Author.Agent, Subject: n.ID, Data: data,
			Title: title, Body: body, Href: w.repairHref(ctx, p, n), Key: "reparacion:" + p.ID.String() + ":" + n.ID,
		}
		if n.Escalated {
			ev.Key, ev.Resolves = ev.Key+":escalado", notify.KindRepair
		}
		fresh, err := w.Hub.Publish(ctx, ev)
		if err != nil {
			failed = errors.Join(failed, fmt.Errorf("%s: %w", n.ID, err))
			continue
		}
		if fresh {
			// Sustituye al aviso de reversión que pudiera haber del mismo cambio.
			if n.Tx > 0 {
				w.Hub.Resolve(ctx, p, notify.KindRevert, trunkTx{trunk, n.Tx}.String())
			}
			continue
		}
		w.Hub.Retitle(ctx, p, notify.KindRepair, n.ID, title, body)
	}
	// Se cierra lo que ya no está abierto en jig: reparado, descartado o caducado, también con jighub apagado.
	if st.repairs == nil || !maps.Equal(st.repairs, open) {
		w.Hub.ResolveExcept(ctx, p, notify.KindRepair, slices.Collect(maps.Keys(open)))
	}
	st.repairs, st.covered = open, covered
	return failed
}

// noticeTrunk es el tronco de un aviso de jig, "" si es el principal: fuera de él el id termina en `.<tronco>` (R7.entrega). El
// id es la clave y el asunto del aviso en jighub, así que el mismo número en dos troncos son dos avisos.
func noticeTrunk(noticeID string) string {
	_, trunk, _ := strings.Cut(noticeID, ".")
	return trunk
}

// heldApproval saca de un aviso `conflict` la aprobación que lo causó y su tronco: jig llama C<n> al aviso de la aprobación A<n>.
func heldApproval(noticeID string) (approval, trunk string) {
	n, _, _ := strings.Cut(strings.TrimPrefix(noticeID, "C"), ".")
	return "A" + n, noticeTrunk(noticeID)
}

// repairHref lleva a lo que se puede mirar: la reversión (o el cambio) de una rotura, que en otro tronco no tiene página de cambio
// y se ve como lo que cambió. Un choque no tiene ningún @N: lleva a lo que retenía esa aprobación. De otro tronco jighub no
// enseña las aprobaciones, así que ahí lleva al proyecto.
func (w *Watcher) repairHref(ctx context.Context, p store.Project, n jigd.RepairNotice) string {
	if n.Kind == "conflict" {
		approval, trunk := heldApproval(n.ID)
		if trunk != "" {
			return w.base(p)
		}
		href, proposal := w.approvalHref(ctx, p, approval)
		if proposal == "" {
			href += "#" + url.PathEscape(approval)
		}
		return href
	}
	tx := n.Tx
	if n.RevertTx != nil {
		tx = *n.RevertTx
	}
	if trunk := noticeTrunk(n.ID); trunk != "" {
		return ui.TrunkChangeHref(w.base(p), trunk, tx)
	}
	return w.base(p) + "/cambio/" + strconv.FormatUint(tx, 10)
}

// repairText dice a quién le toca, desde cuándo, quién lo tomó y cuándo caduca.
func repairText(n jigd.RepairNotice, project string, nowMs int64, byHand bool) (title, body string) {
	at := func(ms int64) string { return ui.FechaHora(time.UnixMilli(ms).Local()) }
	tx, who := "@"+strconv.FormatUint(n.Tx, 10), n.Author.Agent
	broke, where := " rompió el tronco de ", ""
	if byHand {
		broke = " se revirtió en "
	}
	if trunk := noticeTrunk(n.ID); trunk != "" {
		broke, where = " rompió el tronco ", trunk+" de "
		if byHand {
			broke = " se revirtió en el tronco "
		}
	}
	title = tx + broke + where + project
	if n.Kind == "conflict" { // sin @N: el cambio se aprobó y no llegó a entrar
		approval, trunk := heldApproval(n.ID)
		title = "El cambio aprobado " + approval + " de " + who + " ya no se une a " + project
		if trunk != "" {
			title = "El cambio aprobado " + approval + " de " + who + " ya no se une al tronco " + trunk + " de " + project
		}
	}
	switch {
	case n.State == "claimed" && n.ClaimedBy != nil:
		title += ": lo repara " + n.ClaimedBy.Agent
		body = "Lo tiene " + n.ClaimedBy.Agent
		if n.LeaseUntilMs != nil {
			body += " hasta el " + at(*n.LeaseUntilMs)
		}
		body += "."
	case n.Escalated:
		title += ": sigue sin reparar"
		body = "Nadie lo ha reparado: ahora es cosa de quien responde por " + who + "."
	case nowMs < n.AuthorUntilMs:
		title += ": falta repararlo"
		body = "Le toca a " + who + "; nadie más puede tomarlo hasta el " + at(n.AuthorUntilMs) + "."
	default:
		title += ": falta repararlo"
		body = "Lo puede tomar quien responde por " + who + "."
	}
	body += " Abierto el " + at(n.CreatedMs) + "; caduca el " + at(n.ExpiresMs) + "."
	if len(n.Tests) > 0 {
		body += " Fallan: " + short(strings.Join(n.Tests[:min(len(n.Tests), 3)], ", "), 200) + "."
	}
	return title, body
}
