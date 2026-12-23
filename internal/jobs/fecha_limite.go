package jobs

import (
	"context"
	"fmt"
	"log/slog"
	"net/url"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/notify"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// Aviso de los issues que vencen. Corre en la pasada de avisos (avisos.go), como los filtros guardados. Uno por issue y fecha:
// se manda la víspera y, si la fecha se puso cuando ya había pasado, mientras no lleve más de dueLate días de retraso. Cambiar la
// fecha vuelve a avisar.
const (
	dueAhead = 1 // días antes
	dueLate  = 7 // días de retraso con los que todavía se avisa
	dueBatch = 200
)

// DueAlerts publica los avisos que tocan a la hora now y dice cuántos. El fallo de uno se anota y no detiene a los demás.
func DueAlerts(ctx context.Context, q store.Querier, hub *notify.Hub, now time.Time) (int, error) {
	today := now.UTC().Truncate(24 * time.Hour)
	due, err := q.ListIssuesDueUnannounced(ctx, store.ListIssuesDueUnannouncedParams{
		Since: pgtype.Date{Time: today.AddDate(0, 0, -dueLate), Valid: true},
		Until: pgtype.Date{Time: today.AddDate(0, 0, dueAhead), Valid: true}, MaxRows: dueBatch,
	})
	if err != nil {
		return 0, err
	}
	sent := 0
	for _, row := range due {
		ok, err := dueAlert(ctx, q, hub, today, row)
		if err != nil {
			slog.WarnContext(ctx, "fecha límite: no se pudo avisar", "issue", row.ID, "error", err)
			continue
		}
		if ok {
			sent++
		}
	}
	return sent, nil
}

func dueAlert(ctx context.Context, q store.Querier, hub *notify.Hub, today time.Time, row store.ListIssuesDueUnannouncedRow) (bool, error) {
	project, err := q.GetProjectByID(ctx, row.ProjectID)
	if err != nil {
		return false, err
	}
	org, err := q.OrgByID(ctx, project.OrgID)
	if err != nil {
		return false, err
	}
	ctx = rls.WithOrg(ctx, project.OrgID)
	assigned, err := q.ListIssueDueTargets(ctx, row.ID)
	if err != nil {
		return false, err
	}
	var to []uuid.UUID
	for _, u := range assigned {
		if u != nil {
			to = append(to, *u)
		}
	}
	// Sin persona asignada (nadie, o solo agentes), se avisa a quien lo abrió.
	if len(to) == 0 && row.AuthorID != nil {
		to = []uuid.UUID{*row.AuthorID}
	}
	date := row.DueOn.Time.Format(time.DateOnly)
	verb := "vence"
	if row.DueOn.Time.Before(today) {
		verb = "venció"
	}
	n := strconv.Itoa(int(row.Number))
	return hub.Publish(ctx, notify.Event{
		Project: project, Kind: notify.KindDue, Subject: "issue #" + n,
		Title:   fmt.Sprintf("#%s %s el %s: %s", n, verb, date, row.Title),
		Href:    "/" + url.PathEscape(org.Slug) + "/" + url.PathEscape(project.Slug) + "/issues/" + n,
		Targets: to,
		Key:     "vence:" + row.ID.String() + ":" + date, // la misma que mira ListIssuesDueUnannounced
	})
}
