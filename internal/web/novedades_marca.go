package web

// La marca de «hay novedades sin leer» junto a la ayuda. Se guarda por cuenta donde ya se guarda hasta dónde miró cada cual
// (notification_prefs.report_seen, con su propia clave), sin tabla nueva. Abrir /ayuda/novedades la quita.

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"jighub/internal/store"
)

const (
	// newsSlug es la página de ayuda con las novedades y la clave con que se apunta que se leyó.
	newsSlug = "novedades"
	// newsTitle es el apartado de la versión más reciente de esa página. Al añadir una versión se cambian este y newsSince.
	newsTitle = "Versión de diciembre de 2026"
)

// newsSince es el día en que se preparó esa versión: a una cuenta creada después no se le marca, no hay antes que comparar.
var newsSince = time.Date(2026, 12, 23, 0, 0, 0, 0, time.UTC)

// newsReadBy recuerda quién ya leyó la versión de este binario, para no preguntarlo en cada página.
var newsReadBy sync.Map

type ctxNews struct{}

func newsOf(ctx context.Context) bool {
	unread, _ := ctx.Value(ctxNews{}).(bool)
	return unread
}

func newsMark() string { return newsSince.Format(time.DateOnly) }

// withNews pone en el contexto si a la persona le falta leer las novedades. Si no se puede saber, no se marca.
func (s *Server) withNews(r *http.Request) *http.Request {
	u, ok := s.currentUser(r)
	if !ok || !u.CreatedAt.Valid || !u.CreatedAt.Time.Before(newsSince) {
		return r
	}
	if _, read := newsReadBy.Load(u.ID); read {
		return r
	}
	raw, err := s.q.ReportSeen(r.Context(), u.ID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return r
	}
	marks := map[string]string{}
	if err == nil && len(raw) > 0 && json.Unmarshal(raw, &marks) != nil {
		return r
	}
	if marks[newsSlug] == newsMark() {
		newsReadBy.Store(u.ID, true)
		return r
	}
	return r.WithContext(context.WithValue(r.Context(), ctxNews{}, true))
}

// markNewsRead apunta que la persona abrió las novedades.
func (s *Server) markNewsRead(r *http.Request, u store.User) {
	if err := s.q.ReportSeenSet(r.Context(), store.ReportSeenSetParams{UserID: u.ID, Scope: newsSlug, Mark: newsMark()}); err != nil {
		slog.WarnContext(r.Context(), "no se pudo apuntar que se leyeron las novedades", "error", err)
		return
	}
	newsReadBy.Store(u.ID, true)
}
