package api

// «Todo hecho»: cierra de una vez los avisos abiertos de quien llama, con la regla de «Para mirar» (internal/notify.DoneAll): lo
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
	Type    string `json:"type,omitempty"`    // solo lo de ese tipo (los de «Para mirar»)
	DryRun  bool   `json:"dry_run,omitempty"` // solo cuenta cuántos cerraría, sin cerrar ninguno
}

type allDoneJSON struct {
	Done   int  `json:"done"`
	DryRun bool `json:"dry_run,omitempty"` // no se cerró ninguno; done son los que cerraría
}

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
	rows, err := a.d.Q.ListInbox(ctx, store.ListInboxParams{UserID: c.actor.ID, MaxFilas: 500})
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
	for _, n := range rows {
		if n.State == "hecha" || !open(n.SavedAt, n.SnoozedUntil) || notify.IsDigest(n.Kind) ||
			!readers.ShowsToToken(ctx, c.actor, n.Kind, n.ProjectID, n.Detail) {
			continue
		}
		project := ""
		if n.ProjectSlug != nil {
			project = *n.OrgSlug + "/" + *n.ProjectSlug
		}
		if !filter.match(n.Kind, project) {
			continue
		}
		keys = append(keys, notify.Key{ID: n.ID})
	}
	if a.t.MentionText != nil { // sin menciones en la lista, tampoco se cierran
		mentions, err := a.d.Q.ListNoticesForUser(ctx, store.ListNoticesForUserParams{RecipientUserID: &c.actor.ID, Limit: 500})
		if err != nil {
			failed()
			return
		}
		for _, n := range mentions {
			if n.ReadAt.Valid || !open(n.SavedAt, n.SnoozedUntil) || !readers.ShowsToToken(ctx, c.actor, n.Kind, &n.ProjectID, nil) {
				continue
			}
			if !filter.match(n.Kind, n.OrgSlug+"/"+n.ProjectSlug) {
				continue
			}
			keys = append(keys, notify.Key{Mention: n.ID})
		}
	}
	if !in.DryRun {
		if err := notify.DoneAll(ctx, a.d.Q, c.actor.ID, keys); err != nil {
			failed()
			return
		}
	}
	ok(w, allDoneJSON{Done: len(keys), DryRun: in.DryRun})
}
