// Package relwatch avisa a quien lo pidió de una versión nueva o de un marcador móvil que se movió
// (docs/diseno/AVISOS-DE-VERSION.md). El permiso se comprueba al pedirlo (quien llama) y otra vez al avisar (aquí).
package relwatch

import (
	"context"
	"errors"
	"log/slog"
	"strconv"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/jigd"
	"jighub/internal/notify"
	"jighub/internal/store"
)

// Topes por persona.
const (
	MaxMarkers = 20  // en un proyecto
	MaxTotal   = 200 // en la instalación (o la organización, con RLS)
	perSweep   = 100 // proyectos por pasada
)

// ErrLimit: la persona ya vigila demasiadas cosas.
var ErrLimit = errors.New("llegaste al tope de avisos: quita alguno antes de añadir otro")

// Jig es lo que se pide a jig.
type Jig interface {
	Markers(ctx context.Context, project string) (jigd.MarkersResult, error)
}

// Service guarda quién espera qué y avisa.
type Service struct {
	pool *pgxpool.Pool
	q    store.Querier
	jig  Jig
}

// New arma el servicio.
func New(pool *pgxpool.Pool, q store.Querier, jig Jig) *Service {
	return &Service{pool: pool, q: q, jig: jig}
}

// Movable son los marcadores móviles del proyecto y el @N al que apuntan.
func (s *Service) Movable(ctx context.Context, p store.Project) (map[string]uint64, error) {
	res, err := s.jig.Markers(ctx, p.JigdProject)
	if err != nil {
		return nil, err
	}
	out := map[string]uint64{}
	for _, m := range res.Markers {
		if m.Kind == "moving" {
			out[m.Name] = m.Tx
		}
	}
	return out, nil
}

// Get dice qué vigila la persona en un proyecto.
func (s *Service) Get(ctx context.Context, project, user uuid.UUID) (releases bool, markers map[string]bool, err error) {
	rows, err := s.pool.Query(ctx, `SELECT marker FROM release_watches WHERE project_id = $1 AND user_id = $2`, project, user)
	if err != nil {
		return false, nil, err
	}
	names, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return false, nil, err
	}
	markers = map[string]bool{}
	for _, n := range names {
		if n == "" {
			releases = true
		} else {
			markers[n] = true
		}
	}
	return releases, markers, nil
}

// Set deja exactamente lo pedido. markers va de nombre a @N de ahora: es desde donde se cuenta un movimiento. Lo que ya se
// vigilaba conserva el suyo, para no perder un movimiento sin avisar.
func (s *Service) Set(ctx context.Context, project, user uuid.UUID, releases bool, markers map[string]uint64) error {
	if len(markers) > MaxMarkers {
		return ErrLimit
	}
	want := map[string]uint64{}
	for name, tx := range markers {
		if name != "" {
			want[name] = tx
		}
	}
	if releases {
		want[""] = 0
	}
	names := make([]string, 0, len(want))
	for name := range want {
		names = append(names, name)
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('relwatch:' || $1::text, 0))`, user); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM release_watches WHERE project_id = $1 AND user_id = $2 AND NOT marker = ANY($3)`, project, user, names); err != nil {
			return err
		}
		for name, at := range want {
			if _, err := tx.Exec(ctx, `INSERT INTO release_watches (project_id, user_id, marker, tx) VALUES ($1, $2, $3, $4)
				ON CONFLICT DO NOTHING`, project, user, name, int64(at)); err != nil {
				return err
			}
		}
		var total int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM release_watches WHERE user_id = $1`, user).Scan(&total); err != nil {
			return err
		}
		if total > MaxTotal {
			return ErrLimit // deshace la transacción entera
		}
		return nil
	})
}

func (s *Service) users(ctx context.Context, sql string, args ...any) ([]uuid.UUID, error) {
	rows, err := s.pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
}

// ReleasePublished avisa de una versión a quien la esperaba, menos a except (el nombre de quien la creó).
func (s *Service) ReleasePublished(ctx context.Context, p store.Project, tag, except string) error {
	users, err := s.users(ctx, `SELECT w.user_id FROM release_watches w JOIN users u ON u.id = w.user_id
		WHERE w.project_id = $1 AND w.marker = '' AND u.handle <> $2`, p.ID, except)
	if err != nil || len(users) == 0 {
		return err
	}
	return s.notify(ctx, p, users, notify.KindRelease, "version "+tag, "Versión "+tag+" publicada en ", "/versiones/"+tag)
}

// Sweep mira los marcadores vigilados y avisa de lo que cambió. ctx tiene que ver todas las organizaciones.
func (s *Service) Sweep(ctx context.Context) error {
	projects, err := s.users(ctx, `SELECT project_id FROM release_watches WHERE marker <> ''
		GROUP BY project_id ORDER BY min(checked_at) LIMIT $1`, perSweep)
	if err != nil {
		return err
	}
	for _, id := range projects {
		if err := s.check(ctx, id); err != nil {
			slog.Warn("avisos de marcador: no se pudo mirar el proyecto", "proyecto", id, "error", err)
		}
		// También si falló: un proyecto que no contesta no deja sin turno a los demás.
		if _, err := s.pool.Exec(ctx, `UPDATE release_watches SET checked_at = now() WHERE project_id = $1 AND marker <> ''`, id); err != nil {
			return err
		}
	}
	return ctx.Err()
}

func (s *Service) check(ctx context.Context, project uuid.UUID) error {
	p, err := s.q.GetProjectByID(ctx, project)
	if err != nil {
		return err
	}
	now, err := s.Movable(ctx, p)
	if err != nil {
		return err
	}
	rows, err := s.pool.Query(ctx, `SELECT DISTINCT marker FROM release_watches WHERE project_id = $1 AND marker <> ''`, project)
	if err != nil {
		return err
	}
	names, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	var failed []error
	for _, name := range names {
		at, alive := now[name]
		// El cambio y la lista de a quién avisar salen de la misma orden: cada movimiento se cuenta una vez.
		var users []uuid.UUID
		if alive {
			users, err = s.users(ctx, `UPDATE release_watches SET tx = $3 WHERE project_id = $1 AND marker = $2 AND tx <> $3 RETURNING user_id`,
				project, name, int64(at))
		} else {
			users, err = s.users(ctx, `DELETE FROM release_watches WHERE project_id = $1 AND marker = $2 RETURNING user_id`, project, name)
		}
		if err == nil && len(users) > 0 {
			n := strconv.FormatUint(at, 10)
			if alive {
				err = s.notify(ctx, p, users, notify.KindMarker, "marcador "+name, "@"+name+" se movió a @"+n+" en ", "/cambio/"+n)
			} else {
				err = s.notify(ctx, p, users, notify.KindMarker, "marcador "+name, "Se borró @"+name+" en ", "/versiones")
			}
		}
		failed = append(failed, err)
	}
	return errors.Join(failed...)
}

// notify deja el aviso en la bandeja de quien todavía puede leer el proyecto. Varios de lo mismo en una hora son uno.
func (s *Service) notify(ctx context.Context, p store.Project, users []uuid.UUID, kind notify.Kind, subject, what, path string) error {
	org, err := s.q.GetOrg(ctx, p.OrgID)
	if err != nil {
		return err
	}
	title := what + org.Slug + "/" + p.Slug
	href := "/" + org.Slug + "/" + p.Slug + path
	readers := notify.NewReader(s.q)
	var failed []error
	for _, user := range users {
		ok, err := readers.UserSees(ctx, user, string(kind), p.ID)
		if err != nil || !ok {
			failed = append(failed, err)
			continue
		}
		_, err = s.q.BumpRecentNotification(ctx, store.BumpRecentNotificationParams{
			UserID: user, ProjectID: &p.ID, Kind: string(kind), Subject: subject, Title: title, Href: href, Detail: []byte("{}"),
		})
		if errors.Is(err, pgx.ErrNoRows) {
			_, err = s.q.InsertNotification(ctx, store.InsertNotificationParams{
				UserID: user, ProjectID: &p.ID, Kind: string(kind), Urgency: string(notify.Immediate), Subject: subject, Title: title, Href: href, Detail: []byte("{}"),
			})
		}
		failed = append(failed, err)
	}
	return errors.Join(failed...)
}

// Export es lo de una persona para «Mis datos». ctx tiene que ver todas las organizaciones. El proyecto va por id: quien arma el
// archivo decide si todavía puede saber cómo se llama.
func Export(ctx context.Context, pool *pgxpool.Pool, user uuid.UUID) ([]byte, error) {
	var out []byte
	err := pool.QueryRow(ctx, `SELECT coalesce(json_agg(json_build_object('proyecto_id', w.project_id, 'marcador', w.marker) ORDER BY p.slug, w.marker), '[]')
		FROM release_watches w JOIN projects p ON p.id = w.project_id WHERE w.user_id = $1`, user).Scan(&out)
	return out, err
}
