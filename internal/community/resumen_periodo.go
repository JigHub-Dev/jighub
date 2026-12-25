package community

// Resumen de un periodo de un proyecto: qué entró y quedó en verde, issues y discusiones abiertas y cerradas, versiones
// publicadas y quién ayudó por primera vez. Se calcula al pedirlo; no se guarda nada. Lo que la moderación ocultó no se nombra
// ni se cuenta, y una sección apagada no sale.

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/mensaje"
	"jighub/internal/secciones"
	"jighub/internal/store"
	"jighub/internal/tapado"
)

const (
	// MaxPeriodDays es el periodo más largo que se resume.
	MaxPeriodDays = 366
	// MaxPeriodChanges y MaxPeriodItems son lo que se nombra como mucho de los cambios y de cada otra lista.
	MaxPeriodChanges = 100
	MaxPeriodItems   = 50
)

// ErrPeriod es un periodo que no se entiende.
var ErrPeriod = errors.New("el periodo se dice con los últimos 1 a 366 días, o con dos fechas AAAA-MM-DD de como mucho 366 días")

// PeriodWindow da el periodo [from, to) que se pide: con since y until (fechas en UTC, las dos incluidas; sin until, hasta
// hoy) o con los últimos days días (7 si no se dice).
func PeriodWindow(days, since, until string, now time.Time) (from, to time.Time, err error) {
	days, since, until = strings.TrimSpace(days), strings.TrimSpace(since), strings.TrimSpace(until)
	if since == "" && until == "" {
		n := 7
		if days != "" {
			n = ContributorDays(days)
			if n < 1 || n > MaxPeriodDays {
				return from, to, ErrPeriod
			}
		}
		return now.AddDate(0, 0, -n), now.Add(time.Hour), nil
	}
	if since == "" {
		return from, to, ErrPeriod
	}
	if from, err = time.Parse(time.DateOnly, since); err != nil {
		return from, to, ErrPeriod
	}
	last := now.UTC()
	if until != "" {
		if last, err = time.Parse(time.DateOnly, until); err != nil {
			return from, to, ErrPeriod
		}
	}
	y, m, d := last.Date()
	to = time.Date(y, m, d+1, 0, 0, 0, 0, time.UTC)
	if !to.After(from) || to.Sub(from) > MaxPeriodDays*24*time.Hour {
		return from, to, ErrPeriod
	}
	return from, to, nil
}

// PeriodChange es un cambio que entró y quedó en verde.
type PeriodChange struct {
	Tx     int64     `json:"tx"`
	Motive string    `json:"motive"`
	Task   string    `json:"task,omitempty"`
	At     time.Time `json:"at"`
}

// PeriodItem es un issue o una discusión.
type PeriodItem struct {
	Number int    `json:"number"`
	Title  string `json:"title"`
	Reason string `json:"reason,omitempty"` // por qué se cerró un issue
}

// PeriodList son cuántos hay y los más nuevos.
type PeriodList struct {
	Total int          `json:"total"`
	Items []PeriodItem `json:"items"`
}

// PeriodRelease es una versión publicada en el periodo.
type PeriodRelease struct {
	Tag        string    `json:"tag"`
	Title      string    `json:"title"`
	Tx         int64     `json:"tx"`
	Trunk      string    `json:"trunk,omitempty"` // el tronco de tx si la versión no se cortó en principal
	At         time.Time `json:"published_at"`
	Prerelease bool      `json:"prerelease,omitempty"`
}

// Period es el resumen de un periodo.
type Period struct {
	From time.Time `json:"from"`
	To   time.Time `json:"to"` // excluido
	// Landed son los cambios que entraron; Verified, los que un verde cubre y siguen; Pending, los que aún no; Reverted, los que
	// se deshicieron.
	Landed   int            `json:"landed"`
	Verified int            `json:"verified"`
	Pending  int            `json:"pending"`
	Reverted int            `json:"reverted"`
	Changes  []PeriodChange `json:"verified_changes"`
	// Las listas de una sección apagada faltan.
	IssuesOpened      *PeriodList     `json:"issues_opened,omitempty"`
	IssuesClosed      *PeriodList     `json:"issues_closed,omitempty"`
	DiscussionsOpened *PeriodList     `json:"discussions_opened,omitempty"`
	DiscussionsClosed *PeriodList     `json:"discussions_closed,omitempty"`
	Releases          []PeriodRelease `json:"releases"`
	Newcomers         []Contributor   `json:"newcomers"`
	// Responses es la salud de respuesta: este periodo y el anterior (salud_respuesta.go).
	Responses ResponseHealth `json:"response_health"`
}

// $1 proyecto, $2 y $3 el periodo.
const periodLandsSQL = `
WITH verde AS (SELECT coalesce(max(tip), 0) AS tip FROM verify_runs WHERE project_id = $1 AND ok),
lands AS (
	SELECT t.tx, t.motive, t.task, t.landed_at,
	       EXISTS (SELECT 1 FROM trunk_index r WHERE r.project_id = t.project_id AND r.kind = 'revert' AND r.of_tx = t.tx) AS rv
	FROM trunk_index t
	WHERE t.project_id = $1 AND t.kind = 'land' AND t.landed_at >= $2 AND t.landed_at < $3
)`

const periodCountsSQL = periodLandsSQL + `
SELECT count(*), count(*) FILTER (WHERE NOT rv AND tx <= verde.tip), count(*) FILTER (WHERE NOT rv AND tx > verde.tip),
       count(*) FILTER (WHERE rv)
FROM lands, verde`

// El motivo de un cambio que entró por una propuesta oculta lleva su título: no se nombra.
const periodChangesSQL = periodLandsSQL + `
SELECT l.tx, l.motive, l.task, l.landed_at
FROM lands l, verde
WHERE NOT l.rv AND l.tx <= verde.tip
  AND NOT EXISTS (SELECT 1 FROM proposals p
	JOIN conv_comments c ON c.project_id = p.project_id AND c.subject_kind = 'proposal' AND c.subject_key = p.number::text AND c.role = 'description'
	JOIN conv_moderation h ON h.comment_id = c.id AND h.kind = 'hidden'
	WHERE p.project_id = $1 AND p.merged_tx = l.tx)
ORDER BY l.tx DESC LIMIT $4`

// issueOpenedHere es la condición de un issue que cuenta como abierto en un periodo: importar no es actividad del periodo.
const issueOpenedHere = `i.imported_at IS NULL AND ` + issueNotHidden

const issueNotHidden = `NOT EXISTS (SELECT 1 FROM conv_comments c JOIN conv_moderation h ON h.comment_id = c.id AND h.kind = 'hidden'
	WHERE c.project_id = i.project_id AND c.subject_kind = 'issue' AND c.subject_key = i.number::text AND c.role = 'description')`

func (s *Service) periodList(ctx context.Context, query string, args ...any) (*PeriodList, error) {
	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	out := &PeriodList{Items: []PeriodItem{}}
	var it PeriodItem
	_, err = pgx.ForEachRow(rows, []any{&it.Number, &it.Title, &it.Reason, &out.Total}, func() error {
		out.Items = append(out.Items, it)
		return nil
	})
	return out, err
}

// PeriodSummary resume lo de p entre from (incluido) y to (excluido). Quien llama ya comprobó que actor puede leer p.
func (s *Service) PeriodSummary(ctx context.Context, actor authz.Actor, p store.Project, from, to time.Time) (Period, error) {
	out := Period{From: from.UTC(), To: to.UTC(), Changes: []PeriodChange{}, Releases: []PeriodRelease{}, Newcomers: []Contributor{}}
	if err := s.pool.QueryRow(ctx, periodCountsSQL, p.ID, from, to).Scan(&out.Landed, &out.Verified, &out.Pending, &out.Reverted); err != nil {
		return out, err
	}
	rows, err := s.pool.Query(ctx, periodChangesSQL, p.ID, from, to, MaxPeriodChanges)
	if err != nil {
		return out, err
	}
	var ch PeriodChange
	if _, err := pgx.ForEachRow(rows, []any{&ch.Tx, &ch.Motive, &ch.Task, &ch.At}, func() error {
		c := ch
		c.At, c.Motive, c.Task = c.At.UTC(), tapado.Texto(mensaje.Titulo(c.Motive)), tapado.Texto(mensaje.SinCorreos(c.Task))
		out.Changes = append(out.Changes, c)
		return nil
	}); err != nil {
		return out, err
	}

	if !secciones.Off(p, secciones.Issues) {
		if out.IssuesOpened, err = s.periodList(ctx, `SELECT i.number, i.title, '', count(*) OVER () FROM issues i
			WHERE i.project_id = $1 AND i.created_at >= $2 AND i.created_at < $3 AND `+issueOpenedHere+`
			ORDER BY i.number DESC LIMIT $4`, p.ID, from, to, MaxPeriodItems); err != nil {
			return out, err
		}
		if out.IssuesClosed, err = s.periodList(ctx, `SELECT i.number, i.title, coalesce(i.close_reason, ''), count(*) OVER () FROM issues i
			WHERE i.project_id = $1 AND i.state = 'closed' AND i.closed_at >= $2 AND i.closed_at < $3 AND `+issueNotHidden+`
			ORDER BY i.closed_at DESC, i.number DESC LIMIT $4`, p.ID, from, to, MaxPeriodItems); err != nil {
			return out, err
		}
	}
	if !secciones.Off(p, secciones.Discussions) {
		if out.DiscussionsOpened, err = s.periodList(ctx, `SELECT number, title, '', count(*) OVER () FROM discussions
			WHERE project_id = $1 AND NOT hidden AND created_at >= $2 AND created_at < $3
			ORDER BY number DESC LIMIT $4`, p.ID, from, to, MaxPeriodItems); err != nil {
			return out, err
		}
		if out.DiscussionsClosed, err = s.periodList(ctx, `SELECT number, title, '', count(*) OVER () FROM discussions
			WHERE project_id = $1 AND NOT hidden AND state = 'cerrada' AND closed_at >= $2 AND closed_at < $3
			ORDER BY closed_at DESC, number DESC LIMIT $4`, p.ID, from, to, MaxPeriodItems); err != nil {
			return out, err
		}
	}

	rows, err = s.pool.Query(ctx, `SELECT tag, title, tx, CASE WHEN trunk = 'principal' THEN '' ELSE trunk END, published_at, prerelease FROM releases
		WHERE project_id = $1 AND state = 'published' AND published_at >= $2 AND published_at < $3
		ORDER BY published_at DESC LIMIT $4`, p.ID, from, to, MaxPeriodItems)
	if err != nil {
		return out, err
	}
	var rel PeriodRelease
	if _, err := pgx.ForEachRow(rows, []any{&rel.Tag, &rel.Title, &rel.Tx, &rel.Trunk, &rel.At, &rel.Prerelease}, func() error {
		r := rel
		r.At = r.At.UTC()
		out.Releases = append(out.Releases, r)
		return nil
	}); err != nil {
		return out, err
	}

	who, err := s.Contributors(ctx, actor, p, from, to)
	if err != nil {
		return out, err
	}
	if n := who.Newcomers(); n != nil {
		out.Newcomers = n
	}
	if out.Responses, err = s.ResponseHealthOf(ctx, []store.Project{p}, from, to); err != nil {
		return out, err
	}
	return out, nil
}
