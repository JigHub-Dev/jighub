package api

// «Lo mío desde mi último cursor»: los avisos y las menciones de quien llama en el orden en que cambiaron, del más viejo al
// más nuevo, para un agente que sondea en vez de recibir webhooks. Es lo de la bandeja (notifications), con la misma regla de
// lectura; los eventos de un proyecto entero son GET …/events (live.go).

import (
	"context"
	"errors"
	"jighub/internal/idioma"
	"jighub/internal/textos"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/authz"
	"jighub/internal/db"
	"jighub/internal/notify"
	"jighub/internal/store"
)

const (
	// eventsSettle es lo que se espera antes de entregar un aviso: el que se escribió hace menos puede tener delante otro
	// sin confirmar, y el cursor lo saltaría para siempre.
	eventsSettle = 10 * time.Second
	// myEventsRounds son las tandas que se leen para llenar una página cuando el token no alcanza parte de lo que hay.
	myEventsRounds = 5
)

// feedCursor es por dónde va quien sondea: la fecha del último visto y cuál fue. key es «m» y el uuid de una mención, «n» y
// el número de un aviso con ceros (a la misma hora, las menciones van antes) o vacía: de esa hora no se ha visto nada.
type feedCursor struct {
	at  time.Time
	key string
}

func (f feedCursor) encode() string {
	return encodeCursor(strconv.FormatInt(f.at.UnixMicro(), 10) + "." + f.key)
}

func (f feedCursor) compare(o feedCursor) int {
	if c := f.at.Compare(o.at); c != 0 {
		return c
	}
	return strings.Compare(f.key, o.key)
}

// after son los puntos desde los que sigue cada fuente.
func (f feedCursor) after() (notice int64, mention uuid.UUID, err error) {
	if f.key == "" {
		return 0, uuid.Nil, nil
	}
	switch f.key[0] {
	case 'n':
		notice, err = strconv.ParseInt(f.key[1:], 10, 64)
		return notice, uuid.Max, err // las menciones de esa hora ya salieron
	case 'm':
		mention, err = uuid.Parse(f.key[1:])
		return 0, mention, err
	}
	return 0, uuid.Nil, errors.New("cursor inválido")
}

func parseFeedCursor(s string) (feedCursor, bool) {
	raw, key, found := strings.Cut(s, ".")
	micros, err := strconv.ParseInt(raw, 10, 64)
	if !found || err != nil || micros < 0 {
		return feedCursor{}, false
	}
	f := feedCursor{at: time.UnixMicro(micros), key: key}
	_, _, err = f.after()
	return f, err == nil
}

// feedItem es una fila leída; view es nil si este token no puede verla (cuenta para el cursor, no para la página).
type feedItem struct {
	at   feedCursor
	view *notificationJSON
}

func (a *API) myEvents(w http.ResponseWriter, r *http.Request, c caller) {
	ctx := r.Context()
	if !a.d.Authz.Can(ctx, c.actor, authz.UserRead, authz.UserRes(c.actor.ID)) {
		a.deny(w, r, c, authz.UserRead, "user", c.actor.Handle)
		return
	}
	limit, cursor, good := params(w, r)
	if !good {
		return
	}
	wait, good := waitOf(w, r)
	if !good {
		return
	}
	failed := func() { fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer los avisos.") }
	now, err := a.d.Q.MyEventsNow(ctx)
	if err != nil {
		failed()
		return
	}
	out := Page[notificationJSON]{Data: []notificationJSON{}}
	from := feedCursor{at: time.UnixMicro(0)}
	switch start := r.URL.Query().Get("start"); {
	case cursor != "":
		if from, good = parseFeedCursor(cursor); !good {
			fail(w, http.StatusBadRequest, "invalid_cursor", "El cursor no es válido: pide los eventos desde el principio.")
			return
		}
	case start == "now":
		next := feedCursor{at: now.Time}.encode()
		out.NextCursor = &next
		ok(w, out)
		return
	case start != "":
		failChoice(w, http.StatusBadRequest, "invalid_request", "start", []string{"now"})
		return
	}
	waiting, leave := a.startWait(c, wait)
	defer leave()
	// Lo que aún no pasó eventsSettle no cuenta: quien aguarda lo recibe cuando lo cumpla.
	pending := func() (bool, error) {
		at, err := a.d.Q.MyEventsNow(ctx)
		if err != nil {
			return false, err
		}
		items, _, err := a.myEventsAfter(ctx, c, r.Header.Get("Accept-Language"), from, at.Time.Add(-eventsSettle), 1)
		return len(items) > 0, err
	}
	for {
		until := now.Time.Add(-eventsSettle)
		for round := 0; round < myEventsRounds && len(out.Data) < limit; round++ {
			items, more, err := a.myEventsAfter(ctx, c, r.Header.Get("Accept-Language"), from, until, limit)
			if err != nil {
				failed()
				return
			}
			for _, it := range items {
				if len(out.Data) == limit {
					break
				}
				from = it.at
				if it.view != nil {
					out.Data = append(out.Data, *it.view)
				}
			}
			if !more {
				break
			}
		}
		if len(out.Data) > 0 || !waiting.nap(ctx, pending) {
			break
		}
		if c, good = a.awake(w, r, c, false); !good {
			return
		}
		if !a.d.Authz.Can(ctx, c.actor, authz.UserRead, authz.UserRes(c.actor.ID)) {
			a.deny(w, r, c, authz.UserRead, "user", c.actor.Handle)
			return
		}
		if now, err = a.d.Q.MyEventsNow(ctx); err != nil {
			failed()
			return
		}
	}
	next := from.encode()
	out.NextCursor = &next
	ok(w, out)
}

// myEventsAfter lee hasta limit filas de cada fuente a partir de from y las junta en orden. more dice que puede haber más.
func (a *API) myEventsAfter(ctx context.Context, c caller, accept string, from feedCursor, until time.Time, limit int) ([]feedItem, bool, error) {
	afterNotice, afterMention, err := from.after()
	if err != nil {
		return nil, false, err
	}
	since := pgtype.Timestamptz{Time: from.at, Valid: true}
	top := pgtype.Timestamptz{Time: until, Valid: true}
	var notices []store.ListNotificationsSinceRow
	var mentions []store.ListNoticesSinceRow
	var lang idioma.Lengua
	err = db.Juntas(ctx, // las dos fuentes, en la misma ida
		func(ctx context.Context) (err error) {
			notices, err = a.d.Q.ListNotificationsSince(ctx, store.ListNotificationsSinceParams{UserID: c.actor.ID, Since: since, AfterID: afterNotice, Until: top, MaxRows: int32(limit)})
			return err
		},
		func(ctx context.Context) (err error) {
			if a.t.MentionText != nil {
				mentions, err = a.d.Q.ListNoticesSince(ctx, store.ListNoticesSinceParams{UserID: c.actor.ID, Since: since, AfterID: afterMention, Until: top, MaxRows: int32(limit)})
			}
			return err
		},
		func(ctx context.Context) error { // el idioma en que se escriben, en la misma ida
			lang = a.LanguageOf(ctx, c.actor.ID, accept)
			return nil
		})
	if err != nil {
		return nil, false, err
	}
	in := idioma.Con(ctx, string(lang))
	base := strings.TrimRight(a.d.BaseURL, "/")
	readers := notify.NewReader(a.d.Q)
	var named []uuid.UUID
	for _, n := range notices {
		named = append(named, notify.Named(n.Kind, n.ProjectID, n.Detail)...)
	}
	for _, m := range mentions {
		named = append(named, m.ProjectID)
	}
	readers.Load(ctx, c.actor, named)
	items := make([]feedItem, 0, len(notices)+len(mentions))
	for _, n := range notices {
		it := feedItem{at: feedCursor{at: n.UpdatedAt.Time, key: "n" + numKey(n.ID)}}
		if readers.ShowsToToken(ctx, c.actor, n.Kind, n.ProjectID, n.Detail) {
			j := notificationJSON{ID: strconv.FormatInt(n.ID, 10), Kind: n.Kind, Urgency: n.Urgency, State: n.State, Title: textos.AvisoGuardado(in, n.Kind, n.Title), Body: textos.AvisoGuardado(in, n.Kind, n.Body),
				Tx: n.Tx, Count: int(n.Count), UpdatedAt: n.UpdatedAt.Time, Saved: n.SavedAt.Valid, HiddenText: hiddenLines(n.Title, n.Body),
				SnoozedUntil: snoozedUntil(n.SnoozedUntil, n.State == "hecha")}
			if n.Href != "" {
				j.URL = base + n.Href
			}
			if n.ProjectSlug != nil && n.OrgSlug != nil {
				j.Project = *n.OrgSlug + "/" + *n.ProjectSlug
			}
			it.view = &j
		}
		items = append(items, it)
	}
	var words func(store.ListNoticesForUserRow) (string, string)
	if len(mentions) > 0 {
		words = a.mentionWords(in)
	}
	for _, m := range mentions {
		it := feedItem{at: feedCursor{at: m.CreatedAt.Time, key: "m" + m.ID.String()}}
		if readers.ShowsToToken(ctx, c.actor, m.Kind, &m.ProjectID, nil) {
			title, path := words(store.ListNoticesForUserRow(m))
			j := notificationJSON{ID: m.ID.String(), Kind: m.Kind, Urgency: string(notify.Immediate), State: "nueva", Title: title, Body: m.Excerpt,
				URL: base + path, Project: m.OrgSlug + "/" + m.ProjectSlug, Count: 1, UpdatedAt: m.CreatedAt.Time, Saved: m.SavedAt.Valid,
				SnoozedUntil: snoozedUntil(m.SnoozedUntil, m.ReadAt.Valid), HiddenText: hiddenLines(title, m.Excerpt)}
			if m.ReadAt.Valid {
				j.State = "hecha"
			}
			it.view = &j
		}
		items = append(items, it)
	}
	if readers.Unchecked() { // el cursor no puede pasar de largo un aviso sin comprobar: no se volvería a pedir
		return nil, false, errors.New("no se pudo comprobar el permiso de algún aviso") // idioma: no (va al registro)
	}
	slices.SortFunc(items, func(x, y feedItem) int { return x.at.compare(y.at) })
	more := len(notices) == limit || len(mentions) == limit
	if len(items) > limit {
		items, more = items[:limit], true
	}
	return items, more, nil
}
