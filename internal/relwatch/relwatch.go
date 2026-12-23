// Package relwatch avisa a quien lo pidió de una versión nueva o de un marcador que se movió, se creó o se borró
// (docs/diseno/AVISOS-DE-VERSION.md). El permiso se comprueba al pedirlo (quien llama) y otra vez al avisar (aquí).
package relwatch

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/jigd"
	"jighub/internal/notify"
	"jighub/internal/store"
	"jighub/internal/tapado"
)

// Topes por persona.
const (
	MaxMarkers = 20  // en un proyecto
	MaxTotal   = 200 // en la instalación (o la organización, con RLS)
	perSweep   = 100 // proyectos por pasada
	maxChanges = 10  // cambios que se nombran en un aviso
)

// ErrLimit: la persona ya vigila demasiadas cosas.
var ErrLimit = errors.New("llegaste al tope de avisos (" + strconv.Itoa(MaxMarkers) + " marcadores por proyecto y " + strconv.Itoa(MaxTotal) + " avisos en total): quita alguno antes de añadir otro")

// Jig es lo que se pide a jig.
type Jig interface {
	Markers(ctx context.Context, project string) (jigd.MarkersResult, error)
}

// detailJig es aparte de Jig: dice quién movió un marcador y qué cambios entran o salen. Sin él, el aviso solo da los @N.
type detailJig interface {
	MarkHistory(ctx context.Context, project, name string) ([]jigd.MarkEvent, error)
	Log(ctx context.Context, project string, from, to uint64, limit int) (jigd.LogResult, error)
}

// Un patrón (`entorno-*`) sigue todos los marcadores cuyo nombre encaje, también los que todavía no existen. Un nombre de
// marcador no lleva `*`, así que nunca se confunden.
var patternRE = regexp.MustCompile(`^[a-z0-9._*-]{1,64}$`)

// IsPattern dice si lo vigilado es un patrón y no el nombre de un marcador.
func IsPattern(s string) bool { return strings.Contains(s, "*") }

// ValidPattern dice si s es un patrón que puede encajar con algún marcador.
func ValidPattern(s string) bool { return IsPattern(s) && patternRE.MatchString(s) }

// Want pasa lo pedido por su nombre a lo que guarda Set: un marcador móvil que hay, un patrón o algo que ya se vigilaba. El
// resto sale en unknown.
func Want(names []string, movable map[string]uint64, watched map[string]bool) (want map[string]uint64, unknown []string) {
	want = map[string]uint64{}
	for _, n := range names {
		tx, ok := movable[n]
		if !ok && !ValidPattern(n) && !watched[n] {
			unknown = append(unknown, n)
			continue
		}
		want[n] = tx
	}
	return want, unknown
}

// BadName explica por qué un nombre pedido no se puede seguir.
func BadName(name string) string {
	if strings.Contains(name, "/") {
		return "Los nombres de marcador no llevan «/»: para seguir una familia usa un patrón como entorno-* o entorno.*"
	}
	return "No hay un marcador móvil con ese nombre: mira los que hay, o usa un patrón con «*» (por ejemplo entorno-*)."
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

// Current son los marcadores propios del proyecto y el @N al que apuntan: todos, y aparte los que se mueven. Los del servidor
// (@verde) no cuentan.
func (s *Service) Current(ctx context.Context, p store.Project) (all, movable map[string]uint64, err error) {
	res, err := s.jig.Markers(ctx, p.JigdProject)
	if err != nil {
		return nil, nil, err
	}
	all, movable = map[string]uint64{}, map[string]uint64{}
	for _, m := range res.Markers {
		all[m.Name] = m.Tx
		if m.Kind == "moving" {
			movable[m.Name] = m.Tx
		}
	}
	return all, movable, nil
}

// matching son los marcadores de all que encajan con el patrón.
func matching(pattern string, all map[string]uint64) map[string]uint64 {
	out := map[string]uint64{}
	for name, tx := range all {
		if ok, _ := path.Match(pattern, name); ok {
			out[name] = tx
		}
	}
	return out
}

// Prime apunta dónde están ahora los marcadores de los patrones recién pedidos: desde ahí se cuenta. Si no llega a hacerse, lo
// hace la siguiente pasada, sin avisar de lo anterior.
func (s *Service) Prime(ctx context.Context, project, user uuid.UUID, all map[string]uint64) error {
	rows, err := s.pool.Query(ctx, `SELECT marker FROM release_watches
		WHERE project_id = $1 AND user_id = $2 AND seen IS NULL AND position('*' in marker) > 0`, project, user)
	if err != nil {
		return err
	}
	patterns, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	for _, pattern := range patterns {
		seen, err := json.Marshal(matching(pattern, all))
		if err != nil {
			return err
		}
		if _, err := s.pool.Exec(ctx, `UPDATE release_watches SET seen = $4
			WHERE project_id = $1 AND user_id = $2 AND marker = $3 AND seen IS NULL`, project, user, pattern, seen); err != nil {
			return err
		}
	}
	return nil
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

// Set deja exactamente lo pedido. markers va de nombre o patrón a @N de ahora (0 en un patrón, ver Prime): es desde donde se
// cuenta un movimiento. Lo que ya se vigilaba conserva el suyo, para no perder un movimiento sin avisar.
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
	return s.notify(ctx, p, users, notify.KindRelease, "version "+tag, "Versión "+tag+" publicada en ", "", "", "/versiones/"+tag)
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

// markerChange es un marcador que cambió: from 0, se creó; to 0, se borró.
type markerChange struct {
	name     string
	from, to uint64
}

func (s *Service) check(ctx context.Context, project uuid.UUID) error {
	p, err := s.q.GetProjectByID(ctx, project)
	if err != nil {
		return err
	}
	now, _, err := s.Current(ctx, p)
	if err != nil {
		return err
	}
	changes, err := s.take(ctx, project, now)
	if err != nil {
		return err
	}
	var failed []error
	for c, users := range changes {
		failed = append(failed, s.tell(ctx, p, c, users))
	}
	return errors.Join(failed...)
}

// take apunta dónde está ahora cada marcador vigilado y devuelve a quién contar cada cambio. Leer y apuntar van en la misma
// transacción: cada movimiento se cuenta una vez. Quien sigue un marcador por su nombre y por un patrón recibe un solo aviso.
func (s *Service) take(ctx context.Context, project uuid.UUID, now map[string]uint64) (map[markerChange][]uuid.UUID, error) {
	type watch struct {
		user   uuid.UUID
		marker string
		tx     int64
		seen   []byte // solo de un patrón; nil: aún no se miró
	}
	type once struct {
		user uuid.UUID
		name string
	}
	out := map[markerChange][]uuid.UUID{}
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT user_id, marker, tx, seen FROM release_watches
			WHERE project_id = $1 AND marker <> '' ORDER BY position('*' in marker), user_id, marker FOR UPDATE`, project)
		if err != nil {
			return err
		}
		watches, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (w watch, err error) {
			err = row.Scan(&w.user, &w.marker, &w.tx, &w.seen)
			return w, err
		})
		if err != nil {
			return err
		}
		told := map[once]bool{}
		add := func(user uuid.UUID, c markerChange) {
			if k := (once{user, c.name}); !told[k] {
				told[k] = true
				out[c] = append(out[c], user)
			}
		}
		for _, w := range watches {
			if !IsPattern(w.marker) {
				at, alive := now[w.marker]
				if alive && at == uint64(w.tx) {
					continue
				}
				add(w.user, markerChange{w.marker, uint64(w.tx), at})
				if alive {
					_, err = tx.Exec(ctx, `UPDATE release_watches SET tx = $4 WHERE project_id = $1 AND user_id = $2 AND marker = $3`,
						project, w.user, w.marker, int64(at))
				} else {
					_, err = tx.Exec(ctx, `DELETE FROM release_watches WHERE project_id = $1 AND user_id = $2 AND marker = $3`,
						project, w.user, w.marker)
				}
				if err != nil {
					return err
				}
				continue
			}
			current := matching(w.marker, now)
			if w.seen != nil {
				seen := map[string]uint64{}
				if err := json.Unmarshal(w.seen, &seen); err != nil {
					return err
				}
				if maps.Equal(seen, current) {
					continue
				}
				for _, name := range slices.Sorted(maps.Keys(current)) {
					if seen[name] != current[name] {
						add(w.user, markerChange{name, seen[name], current[name]})
					}
				}
				for _, name := range slices.Sorted(maps.Keys(seen)) {
					if _, alive := current[name]; !alive {
						add(w.user, markerChange{name, seen[name], 0})
					}
				}
			}
			b, err := json.Marshal(current)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `UPDATE release_watches SET seen = $4 WHERE project_id = $1 AND user_id = $2 AND marker = $3`,
				project, w.user, w.marker, b); err != nil {
				return err
			}
		}
		return nil
	})
	return out, err
}

// tell escribe el aviso de un cambio. Quien lo hizo no lo recibe.
func (s *Service) tell(ctx context.Context, p store.Project, c markerChange, users []uuid.UUID) error {
	who := s.mover(ctx, p, c)
	if who != "" {
		var err error
		if users, err = s.users(ctx, `SELECT id FROM users WHERE id = ANY($1) AND handle <> $2`, users, who); err != nil {
			return err
		}
	}
	if len(users) == 0 {
		return nil
	}
	from, to := strconv.FormatUint(c.from, 10), strconv.FormatUint(c.to, 10)
	var what, href, body string
	switch {
	case c.to == 0:
		what, href = "Se borró @"+c.name+" (estaba en @"+from+") en ", "/troncos"
	case c.from == 0:
		what, href = "Se creó @"+c.name+" en @"+to+" en ", "/cambio/"+to
	default:
		what = "@" + c.name + " se movió de @" + from + " a @" + to + " en "
		lo, hi := from, to
		if c.from > c.to {
			lo, hi = to, from
		}
		href = "/comparar/@" + lo + "..@" + hi
		body = s.changes(ctx, p, c)
	}
	tail := ""
	if who != "" {
		tail = ", por " + who
	}
	return s.notify(ctx, p, users, notify.KindMarker, "marcador "+c.name, what, tail, body, href)
}

// mover es quién hizo el cambio según la historia del marcador, o "" si no se sabe.
func (s *Service) mover(ctx context.Context, p store.Project, c markerChange) string {
	d, ok := s.jig.(detailJig)
	if !ok {
		return ""
	}
	h, err := d.MarkHistory(ctx, p.JigdProject, c.name)
	if err != nil || len(h) == 0 {
		return ""
	}
	last := h[len(h)-1]
	if c.to == 0 && last.Op != "delete" || c.to != 0 && last.Tx != c.to {
		return "" // la historia no es la de este cambio: mejor no decir quién que decirlo mal
	}
	return last.By
}

// changes dice qué cambios entran (o salen, si el marcador volvió atrás) con un movimiento.
func (s *Service) changes(ctx context.Context, p store.Project, c markerChange) string {
	d, ok := s.jig.(detailJig)
	if !ok {
		return ""
	}
	lo, hi, verb := c.from, c.to, "Entran"
	if lo > hi {
		lo, hi, verb = hi, lo, "Salen"
	}
	res, err := d.Log(ctx, p.JigdProject, lo+1, hi, maxChanges+1)
	if err != nil || len(res.Records) == 0 {
		return ""
	}
	var list []string
	for _, r := range res.Records[:min(len(res.Records), maxChanges)] {
		motive, _, _ := strings.Cut(tapado.Texto(r.Motive), "\n") // antes de recortar
		if short := []rune(motive); len(short) > 80 {
			motive = string(short[:79]) + "…"
		}
		list = append(list, strings.TrimSpace("@"+strconv.FormatUint(r.Tx, 10)+" "+motive))
	}
	if len(res.Records) > maxChanges {
		list = append(list, "y más")
	}
	return verb + ": " + strings.Join(list, "; ")
}

// notify deja el aviso en la bandeja de quien todavía puede leer el proyecto. Varios de lo mismo en una hora son uno.
func (s *Service) notify(ctx context.Context, p store.Project, users []uuid.UUID, kind notify.Kind, subject, what, tail, body, page string) error {
	org, err := s.q.GetOrg(ctx, p.OrgID)
	if err != nil {
		return err
	}
	title := what + org.Slug + "/" + p.Slug + tail
	href := "/" + org.Slug + "/" + p.Slug + page
	readers := notify.NewReader(s.q)
	var failed []error
	for _, user := range users {
		ok, err := readers.UserSees(ctx, user, string(kind), p.ID)
		if err != nil || !ok {
			failed = append(failed, err)
			continue
		}
		_, err = s.q.BumpRecentNotification(ctx, store.BumpRecentNotificationParams{
			UserID: user, ProjectID: &p.ID, Kind: string(kind), Subject: subject, Title: title, Body: body, Href: href, Detail: []byte("{}"),
		})
		if errors.Is(err, pgx.ErrNoRows) {
			_, err = s.q.InsertNotification(ctx, store.InsertNotificationParams{
				UserID: user, ProjectID: &p.ID, Kind: string(kind), Urgency: string(notify.Immediate), Subject: subject, Title: title, Body: body, Href: href, Detail: []byte("{}"),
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
