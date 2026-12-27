package api

// «Todo hecho»: cierra de una vez los avisos abiertos de quien llama, con la regla de «Avisos» (internal/notify.DoneAll): lo
// guardado, lo pospuesto y los resúmenes se quedan. Un token solo cierra lo que ese mismo token puede leer.

import (
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/authz"
	"jighub/internal/notify"
	"jighub/internal/store"
)

type allDoneIn struct {
	Project string `json:"project,omitempty"` // organización/proyecto: solo lo de ese
	Type    string `json:"type,omitempty"`    // solo lo de ese tipo (los de «Avisos»)
	DryRun  bool   `json:"dry_run,omitempty"` // solo cuenta cuántos cerraría, sin cerrar ninguno
}

type allDoneJSON struct {
	Done   int  `json:"done"`
	DryRun bool `json:"dry_run,omitempty"` // no se cerró ninguno; done son los que cerraría
	// Truncated: se llegó al tope de una llamada y pueden quedar más; repítela.
	Truncated bool `json:"truncated,omitempty"`
}

// doneAllBatch es cuántos avisos (y cuántas menciones) cierra una llamada; doneAllScan, cuántos mira para juntarlos, porque
// el token o los filtros pueden dejar fuera a muchos.
const (
	doneAllBatch = 500
	doneAllScan  = 5000
)

func (a *API) notificationsDoneAll(w http.ResponseWriter, r *http.Request, c caller) {
	ctx := r.Context()
	if !a.d.Authz.Can(ctx, c.actor, authz.UserNotifications, authz.UserRes(c.actor.ID)) {
		a.deny(w, r, c, authz.UserNotifications, "user", c.actor.Handle)
		return
	}
	var in allDoneIn
	if !readJSON(w, r, &in) {
		return
	}
	filter := noticeFilter{Type: in.Type, Project: in.Project}
	if !filter.ok(w) {
		return
	}
	failed := func() {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron marcar los avisos.")
	}
	rows, err := a.d.Q.ListClosableNotifications(ctx, store.ListClosableNotificationsParams{UserID: c.actor.ID, MaxFilas: doneAllScan})
	if err != nil {
		failed()
		return
	}
	now := time.Now()
	open := func(saved, snoozed pgtype.Timestamptz) bool {
		return !saved.Valid && (!snoozed.Valid || !snoozed.Time.After(now))
	}
	readers := notify.NewReader(a.d.Q)
	var keys []notify.Key
	truncated := len(rows) == doneAllScan
	for _, n := range rows {
		if !readers.ShowsToToken(ctx, c.actor, n.Kind, n.ProjectID, n.Detail) {
			continue
		}
		project := ""
		if n.ProjectSlug != nil {
			project = *n.OrgSlug + "/" + *n.ProjectSlug
		}
		if !filter.match(n.Kind, project) {
			continue
		}
		if len(keys) == doneAllBatch {
			truncated = true
			break
		}
		keys = append(keys, notify.Key{ID: n.ID})
	}
	if a.t.MentionText != nil { // sin menciones en la lista, tampoco se cierran
		mentions, err := a.d.Q.ListNoticesForUser(ctx, store.ListNoticesForUserParams{RecipientUserID: &c.actor.ID, Limit: doneAllScan})
		if err != nil {
			failed()
			return
		}
		truncated = truncated || len(mentions) == doneAllScan
		closing := 0
		for _, n := range mentions {
			if n.ReadAt.Valid || !open(n.SavedAt, n.SnoozedUntil) || !readers.ShowsToToken(ctx, c.actor, n.Kind, &n.ProjectID, nil) {
				continue
			}
			if !filter.match(n.Kind, n.OrgSlug+"/"+n.ProjectSlug) {
				continue
			}
			if closing == doneAllBatch {
				truncated = true
				break
			}
			closing++
			keys = append(keys, notify.Key{Mention: n.ID})
		}
	}
	if readers.Unchecked() { // cerrar solo una parte y decir «hechos N» daría por cerrado el resto
		failUnchecked(w)
		return
	}
	if !in.DryRun {
		if err := notify.DoneAll(ctx, a.d.Q, c.actor.ID, keys); err != nil {
			failed()
			return
		}
	}
	ok(w, allDoneJSON{Done: len(keys), DryRun: in.DryRun, Truncated: truncated})
}
