package jobs

import (
	"context"
	"log/slog"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/diferido"
	"jighub/internal/issues"
	"jighub/internal/notify"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// Avisos de los filtros guardados (docs/diseno/FILTROS-GUARDADOS.md). Corren dentro de la pasada de avisos (avisos.go) en vez de
// ser un trabajo propio: un tipo de trabajo nuevo pediría una cola que la versión anterior no atendiera.
const (
	filterAlertEvery  = 5 * time.Minute // cada cuánto se vuelve a mirar uno
	filterAlertPause  = time.Hour       // como mucho un aviso por filtro y persona en este tiempo
	filterAlertBatch  = 50
	filterAlertPer    = 5 // de una misma cuenta, por pasada
	filterAlertBudget = 20 * time.Second
	filterSeenMax     = 5000
	filterNamed       = 10 // números que se nombran en el aviso
)

// FilterAlerts revisa los avisos de filtros que tocan a la hora now y dice cuántos publicó. ctx cruza organizaciones: cada filtro
// se mira después solo en la suya. El fallo de uno se anota en el registro y no detiene a los demás.
func FilterAlerts(ctx context.Context, pool store.DBTX, q store.Querier, hub *notify.Hub, now time.Time) (int, error) {
	due, err := q.ListIssueFilterAlertsDue(ctx, store.ListIssueFilterAlertsDueParams{
		Before: pgtype.Timestamptz{Time: now.Add(-filterAlertEvery), Valid: true}, MaxRows: filterAlertBatch, PerUser: filterAlertPer,
	})
	if err != nil {
		return 0, err
	}
	sent, start := 0, time.Now()
	for _, row := range due {
		if time.Since(start) > filterAlertBudget {
			break // lo que quede sigue siendo lo más antiguo en la pasada siguiente
		}
		ok, err := filterAlert(ctx, pool, q, hub, now, row)
		if err != nil {
			slog.WarnContext(ctx, "filtros: no se pudo revisar un aviso", "filtro", row.FilterID, "error", err)
			// Se anota la hora para que uno que falla siempre no tape a los demás.
			if err := q.TouchIssueFilterAlert(ctx, store.TouchIssueFilterAlertParams{FilterID: row.FilterID, UserID: row.UserID, CheckedAt: pgtype.Timestamptz{Time: now, Valid: true}}); err != nil {
				slog.WarnContext(ctx, "filtros: no se pudo anotar la hora de un aviso", "filtro", row.FilterID, "error", err)
			}
		}
		if ok {
			sent++
		}
	}
	return sent, nil
}

func filterAlert(ctx context.Context, pool store.DBTX, q store.Querier, hub *notify.Hub, now time.Time, row store.ListIssueFilterAlertsDueRow) (bool, error) {
	save := store.SaveIssueFilterAlertParams{
		FilterID: row.FilterID, UserID: row.UserID, Seen: row.Seen, Ready: row.Ready, TooBroad: row.TooBroad, Round: row.Round, WasRound: row.Round,
		NotifiedAt: row.NotifiedAt, CheckedAt: pgtype.Timestamptz{Time: now, Valid: true},
	}
	if save.Seen == nil {
		save.Seen = []int32{}
	}
	// El permiso se pregunta en cada pasada, antes de mirar nada del proyecto. Sin él no se avisa y, si vuelve, se empieza a
	// contar desde entonces (ready = false) en vez de contarle de golpe lo que pasó mientras no podía verlo.
	reads, err := notify.NewReader(q).User(ctx, row.UserID, row.ProjectID)
	if err != nil {
		return false, err
	}
	user, err := q.GetUser(ctx, row.UserID)
	if err != nil {
		return false, err
	}
	if !reads || user.DisabledAt.Valid {
		save.Ready = false
		return false, q.SaveIssueFilterAlert(ctx, save)
	}
	// Encendido con un token: vale lo más estrecho entre él y la cuenta. Revocado o vencido, el aviso se apaga, como las reglas.
	limit, err := issues.AlertLimit(ctx, pool, row.FilterID, row.UserID)
	if err != nil {
		return false, err
	}
	within, alive, err := diferido.Actors(ctx, pool, now, authz.ActorOf(user), limit)
	if err != nil {
		return false, err
	}
	if !alive {
		slog.InfoContext(ctx, "filtros: aviso apagado, su token ya no vale", "filtro", row.FilterID)
		return false, q.DeleteIssueFilterAlert(ctx, store.DeleteIssueFilterAlertParams{FilterID: row.FilterID, UserID: row.UserID})
	}
	if reads, err = diferido.AllRead(ctx, q, within, row.ProjectID); err != nil {
		return false, err
	} else if !reads {
		save.Ready = false
		return false, q.SaveIssueFilterAlert(ctx, save)
	}
	project, err := q.GetProjectByID(ctx, row.ProjectID)
	if err != nil {
		return false, err
	}
	org, err := q.OrgByID(ctx, project.OrgID)
	if err != nil {
		return false, err
	}
	ctx = rls.WithOrg(ctx, project.OrgID)
	query := issues.ParseQuery(row.Search)
	if query.UsesMe() {
		query = query.Resolve(user.Handle)
	}
	query = query.WithFactoryNames() // como la lista: el filtro pudo guardarse con el nombre en inglés
	found, over, err := issues.Matching(ctx, q, row.UserID, conv.Project{ID: project.ID, OrgID: org.ID, OrgSlug: org.Slug, Slug: project.Slug}, query, issues.MaxFilterMatches, within...)
	if err != nil {
		return false, err
	}
	if over {
		save.TooBroad, save.Ready = true, false
		return false, q.SaveIssueFilterAlert(ctx, save)
	}
	save.TooBroad = false

	seen := make(map[int32]bool, len(row.Seen))
	for _, n := range row.Seen {
		seen[n] = true
	}
	var news, silent []int32
	for _, m := range found {
		switch {
		case seen[m.Number]:
		case !row.Ready || m.AuthorID != nil && *m.AuthorID == row.UserID: // lo que ya había y lo que abrió ella
			silent = append(silent, m.Number)
		default:
			news = append(news, m.Number)
		}
	}
	save.Ready = true
	sent := false
	held := row.NotifiedAt.Valid && now.Sub(row.NotifiedAt.Time) < filterAlertPause
	if len(news) > 0 && !held {
		// La clave no cambia hasta que se guarda la ronda: si guardar falla, repetir no vuelve a avisar.
		sent, err = hub.Publish(ctx, notify.Event{
			Project: project, Kind: notify.KindFilter, Subject: "filtro " + row.FilterID.String(),
			Title:   filterNoticeTitle(row.Name, news),
			Href:    "/" + url.PathEscape(org.Slug) + "/" + url.PathEscape(project.Slug) + "/issues?" + url.Values{"q": {row.Search}}.Encode(),
			Targets: []uuid.UUID{row.UserID},
			Key:     "filtro:" + row.FilterID.String() + ":" + row.UserID.String() + ":" + strconv.FormatInt(row.CreatedAt.Time.UnixNano(), 10) + ":" + strconv.Itoa(int(row.Round)),
		})
		if err != nil {
			return false, err
		}
		silent = append(silent, news...)
		save.Round++
		save.NotifiedAt = pgtype.Timestamptz{Time: now, Valid: true}
	}
	save.Seen = filterSeen(save.Seen, silent, found)
	return sent, q.SaveIssueFilterAlert(ctx, save)
}

// filterSeen añade added a seen. Pasado el tope olvida primero lo más antiguo que ya no cumple el filtro: olvidar uno que aún
// cumple lo volvería a avisar.
func filterSeen(seen, added []int32, found []issues.FilterMatch) []int32 {
	out := append(append([]int32{}, seen...), added...)
	drop := len(out) - filterSeenMax
	if drop <= 0 {
		return out
	}
	still := make(map[int32]bool, len(found))
	for _, m := range found {
		still[m.Number] = true
	}
	kept := out[:0]
	for _, n := range out {
		if drop > 0 && !still[n] {
			drop--
			continue
		}
		kept = append(kept, n)
	}
	return kept
}

// filterNoticeTitle lleva el nombre del filtro y los números, nunca títulos de issues: un aviso guardado y enviado por correo no
// se reescribe cuando alguien corrige o elimina un título.
func filterNoticeTitle(name string, news []int32) string {
	what := " issues nuevos"
	if len(news) == 1 {
		what = " issue nuevo"
	}
	var nums []string
	for i, n := range news {
		if i == filterNamed {
			break
		}
		nums = append(nums, "#"+strconv.Itoa(int(n)))
	}
	list := strings.Join(nums, ", ")
	if rest := len(news) - len(nums); rest > 0 {
		list += " y " + strconv.Itoa(rest) + " más"
	}
	return strconv.Itoa(len(news)) + what + " en el filtro «" + name + "»: " + list
}
