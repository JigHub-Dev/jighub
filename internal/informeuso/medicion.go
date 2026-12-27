package informeuso

// La medición de uso por organización y mes, para facturar. No cobra nada ni habla con ningún proveedor de pago: un trabajo
// de la cola toma una foto al día de cada organización (Medir) y Mes resume las de un mes natural (UTC) junto a las
// ejecuciones de tareas, en JSON o en CSV. Lo usan «jighub admin medicion», la API y jh.

import (
	"context"
	"encoding/csv"
	"io"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/hojacsv"
	"jighub/internal/idioma"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// ErrMes es el mes mal escrito o que aún no ha empezado.
var ErrMes = idioma.NuevoError(textos.OrgDMonthFormat)

// Medicion es el uso de cada organización en un mes.
type Medicion struct {
	Month         string    `json:"month"` // AAAA-MM
	Generated     time.Time `json:"generated_at"`
	Complete      bool      `json:"complete"` // el mes ya terminó: las cifras no van a cambiar
	Organizations []Uso     `json:"organizations"`
}

// Uso es lo medido de una organización. Los máximos y la media salen de sus fotos diarias (Days); las ejecuciones se cuentan
// una a una.
type Uso struct {
	Slug           string `json:"organization"`
	Name           string `json:"name"`
	Plan           string `json:"plan"` // el de la última foto del mes
	Days           int    `json:"days_measured"`
	MembersPeak    int    `json:"members_peak"`
	AgentsPeak     int    `json:"agents_peak"`
	ProjectsPeak   int    `json:"projects_peak"`
	StoragePeak    int64  `json:"storage_bytes_peak"`
	StorageAverage int64  `json:"storage_bytes_average"`
	Runs           int    `json:"task_runs"`
}

func diaUTC(t time.Time) time.Time {
	y, m, d := t.UTC().Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// ParseMes lee «AAAA-MM» como el primer día de ese mes; vacío es el mes en curso.
func ParseMes(s string, ahora time.Time) (time.Time, error) {
	y, m, _ := ahora.UTC().Date()
	current := time.Date(y, m, 1, 0, 0, 0, 0, time.UTC)
	if s == "" {
		return current, nil
	}
	month, err := time.Parse("2006-01", s)
	if err != nil || month.After(current) {
		return time.Time{}, ErrMes
	}
	return month, nil
}

// Medir toma la foto de hoy de cada organización que aún no la tiene y devuelve cuántas tomó. Repetirlo el mismo día no
// cambia nada.
func Medir(ctx context.Context, pool *pgxpool.Pool, ahora time.Time) (int, error) {
	ctx = rls.Maintenance(ctx, "medición diaria de uso por organización") // idioma: no
	q := store.New(pool)
	day := pgtype.Date{Time: diaUTC(ahora), Valid: true}
	missing, err := q.CountOrgsWithoutUsageDay(ctx, day)
	if err != nil || missing == 0 {
		return 0, err
	}
	orgs, err := organizaciones(ctx, pool)
	if err != nil {
		return 0, err
	}
	taken := 0
	for _, o := range orgs {
		n, err := q.AddOrgUsageDay(ctx, store.AddOrgUsageDayParams{Day: day, Slug: o.Slug, StorageBytes: o.Total})
		if err != nil {
			return taken, err
		}
		taken += int(n)
	}
	return taken, nil
}

// Mes resume el mes que empieza en month (ParseMes). Salen las organizaciones con alguna foto o alguna ejecución en él.
func Mes(ctx context.Context, pool *pgxpool.Pool, month, ahora time.Time) (Medicion, error) {
	ctx = rls.Maintenance(ctx, "medición de uso del mes") // idioma: no
	rows, err := store.New(pool).ListOrgUsageOfMonth(ctx, pgtype.Date{Time: month, Valid: true})
	if err != nil {
		return Medicion{}, err
	}
	out := Medicion{Month: month.Format("2006-01"), Generated: ahora.UTC(), Complete: !ahora.Before(month.AddDate(0, 1, 0)),
		Organizations: []Uso{}}
	for _, r := range rows {
		out.Organizations = append(out.Organizations, Uso{Slug: r.Slug, Name: r.Name, Plan: r.Plan, Days: int(r.Days),
			MembersPeak: int(r.MembersPeak), AgentsPeak: int(r.AgentsPeak), ProjectsPeak: int(r.ProjectsPeak),
			StoragePeak: r.StoragePeak, StorageAverage: r.StorageAverage, Runs: int(r.Runs)})
	}
	return out, nil
}

// WriteCSV escribe una fila por organización, con el mes en cada una para poder juntar varios archivos.
func (m Medicion) WriteCSV(w io.Writer) error {
	cw := csv.NewWriter(w)
	_ = cw.Write([]string{"month", "complete", "organization", "name", "plan", "days_measured", "members_peak", "agents_peak",
		"projects_peak", "storage_bytes_peak", "storage_bytes_average", "task_runs"})
	for _, u := range m.Organizations {
		n := strconv.Itoa
		_ = cw.Write([]string{m.Month, strconv.FormatBool(m.Complete), hojacsv.Celda(u.Slug), hojacsv.Celda(u.Name), hojacsv.Celda(u.Plan), n(u.Days),
			n(u.MembersPeak), n(u.AgentsPeak), n(u.ProjectsPeak), strconv.FormatInt(u.StoragePeak, 10),
			strconv.FormatInt(u.StorageAverage, 10), n(u.Runs)})
	}
	cw.Flush()
	return cw.Error()
}
