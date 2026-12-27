package api

// Las menciones de la conversación (`conv_notices`) en los avisos de la API, con las reglas de «Avisos»: solo de proyectos
// que la cuenta lee y el token alcanza, y sin el extracto de lo borrado, oculto o editado (eso lo decide la consulta).

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/conv"
	"jighub/internal/esperapormi"
	"jighub/internal/notify"
	"jighub/internal/store"
)

// mentions son las menciones de quien llama. Una sola consulta; el permiso se pregunta una vez por proyecto (readers).
func (a *API) mentions(ctx context.Context, c caller, readers *notify.Reader, covered func(esperapormi.Notice) bool, done, snoozed, saved bool) ([]notificationJSON, error) {
	if a.t.MentionText == nil {
		return nil, nil
	}
	var rows []store.ListNoticesForUserRow
	var err error
	if saved {
		var kept []store.ListSavedNoticesRow
		kept, err = a.d.Q.ListSavedNotices(ctx, &c.actor.ID)
		for _, row := range kept {
			rows = append(rows, store.ListNoticesForUserRow(row))
		}
		done = true // un guardado leído sigue guardado
	} else {
		// Las sin leer van primero en la consulta: el tope no las deja fuera por leídas.
		rows, err = a.d.Q.ListNoticesForUser(ctx, store.ListNoticesForUserParams{RecipientUserID: &c.actor.ID, Limit: 500})
	}
	if err != nil {
		return nil, err
	}
	base := strings.TrimRight(a.d.BaseURL, "/")
	now := time.Now()
	var out []notificationJSON
	named := make([]uuid.UUID, 0, len(rows))
	for _, n := range rows {
		named = append(named, n.ProjectID)
	}
	readers.Load(ctx, c.actor, named)
	for _, n := range rows {
		read := n.ReadAt.Valid
		if read && !done || !readers.ShowsToToken(ctx, c.actor, n.Kind, &n.ProjectID, nil) {
			continue
		}
		isSnoozed := !read && n.SnoozedUntil.Valid && n.SnoozedUntil.Time.After(now)
		if isSnoozed && !snoozed {
			continue
		}
		title, path := a.t.MentionText(n)
		if !read && !n.SavedAt.Valid && covered(esperapormi.Notice{Kind: n.Kind, Project: n.ProjectID, Href: path}) {
			continue
		}
		j := notificationJSON{ID: n.ID.String(), Kind: n.Kind, Urgency: string(notify.Immediate), State: "nueva", Title: title, Body: n.Excerpt,
			URL: base + path, Project: n.OrgSlug + "/" + n.ProjectSlug, Count: 1, UpdatedAt: n.CreatedAt.Time, Saved: n.SavedAt.Valid,
			HiddenText: hiddenLines(title, n.Excerpt)}
		if read {
			j.State = "hecha"
		}
		if isSnoozed {
			t := n.SnoozedUntil.Time
			j.SnoozedUntil = &t
		}
		out = append(out, j)
	}
	return out, nil
}

// sortNotifications ordena como «Avisos»: de lo más nuevo a lo más viejo, con lo hecho al final. El id desempata para que
// el cursor siga donde quedó.
func sortNotifications(list []notificationJSON) {
	slices.SortFunc(list, func(a, b notificationJSON) int {
		if x, y := a.State == "hecha", b.State == "hecha"; x != y {
			if x {
				return 1
			}
			return -1
		}
		if c := b.UpdatedAt.Compare(a.UpdatedAt); c != 0 {
			return c
		}
		return strings.Compare(b.ID, a.ID)
	})
}

// markMention es markNotification sobre una mención: solo tiene sin leer (nueva) y leída (hecha).
func (a *API) markMention(w http.ResponseWriter, r *http.Request, c caller, id uuid.UUID, in notificationMark, until time.Time) {
	ctx := r.Context()
	get := func() (store.ConvNotice, error) {
		return a.d.Q.GetNotice(ctx, store.GetNoticeParams{ID: id, RecipientUserID: &c.actor.ID})
	}
	n, err := get()
	if errors.Is(err, pgx.ErrNoRows) || err == nil && !notify.NewReader(a.d.Q).ShowsToToken(ctx, c.actor, n.Kind, &n.ProjectID, nil) {
		fail(w, http.StatusNotFound, "not_found", "No tienes ese aviso.")
		return
	}
	if err == nil {
		err = a.applyMark(ctx, c.actor.ID, notify.Key{Mention: id}, in, until)
	}
	if errors.Is(err, conv.ErrNoThread) {
		failNoThread(w)
		return
	}
	if err == nil {
		n, err = get()
	}
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo marcar el aviso.")
		return
	}
	state := "nueva"
	if n.ReadAt.Valid {
		state = "hecha"
	}
	ok(w, notificationMarked{ID: n.ID.String(), State: state, Saved: n.SavedAt.Valid, SnoozedUntil: snoozedUntil(n.SnoozedUntil, n.ReadAt.Valid), Muted: in.Mute})
}
