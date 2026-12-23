package trafico

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/store"
)

// Day son las cifras de un día (UTC).
type Day struct {
	Date            time.Time
	Views, Visitors int64
}

// Item es una página o un dominio con sus visitas en todo el tramo.
type Item struct {
	Name  string
	Views int64
}

// Report es el tráfico de un proyecto en los últimos Days días.
type Report struct {
	Days             []Day // los Days días, del más antiguo a hoy, con ceros donde no hubo nada
	Views            int64
	Pages, Referrers []Item // las TopN de cada tipo, de más a menos
	OtherPages       int64  // visitas de las páginas que no salen en Pages
	OtherReferrers   int64  // lo mismo de las procedencias
}

// Load lee el informe de un proyecto. Quien llama comprueba antes el permiso.
func Load(ctx context.Context, q store.Querier, project uuid.UUID, now time.Time) (Report, error) {
	since := Since(now)
	from := pgtype.Date{Time: since, Valid: true}
	rep := Report{Days: make([]Day, Days)}
	for i := range rep.Days {
		rep.Days[i].Date = since.AddDate(0, 0, i)
	}
	rows, err := q.ListTrafficDays(ctx, store.ListTrafficDaysParams{ProjectID: project, Since: from})
	if err != nil {
		return Report{}, err
	}
	for _, r := range rows {
		if i := int(r.Day.Time.Sub(since) / (24 * time.Hour)); i >= 0 && i < Days {
			rep.Days[i].Views, rep.Days[i].Visitors = r.Views, r.Visitors
			rep.Views += r.Views
		}
	}
	for _, kind := range []string{KindPage, KindReferrer} {
		items, err := q.SumTrafficItems(ctx, store.SumTrafficItemsParams{ProjectID: project, Kind: kind, Since: from})
		if err != nil {
			return Report{}, err
		}
		var top []Item
		var other int64
		for _, it := range items {
			if it.Name == "" || len(top) == TopN {
				other += it.Views
				continue
			}
			top = append(top, Item{Name: it.Name, Views: it.Views})
		}
		if kind == KindPage {
			rep.Pages, rep.OtherPages = top, other
		} else {
			rep.Referrers, rep.OtherReferrers = top, other
		}
	}
	return rep, nil
}
