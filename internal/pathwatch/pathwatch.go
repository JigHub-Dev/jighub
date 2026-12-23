// Package pathwatch avisa a quien lo pidió cuando en el tronco principal entra un cambio que toca un archivo o una carpeta
// (docs/diseno/AVISOS-DE-RUTA.md). Qué cambios tocan qué sale del índice de rutas (path_touch), que ponen al día los trabajos
// de siempre: aquí no se habla con jig.
package pathwatch

import (
	"context"
	"errors"
	"log/slog"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/authz"
	"jighub/internal/notify"
	"jighub/internal/store"
)

const (
	MaxPerProject = 20   // rutas de una persona en un proyecto
	MaxTotal      = 200  // rutas de una persona en la instalación (o la organización, con RLS)
	MaxPath       = 1024 // bytes de una ruta
	perSweep      = 100  // proyectos por pasada
)

var (
	ErrLimit = errors.New("llegaste al tope de rutas seguidas (" + strconv.Itoa(MaxPerProject) + " por proyecto y " + strconv.Itoa(MaxTotal) + " en total): quita alguna antes de añadir otra")
	ErrPath  = errors.New("esa ruta no vale: escribe la de un archivo o una carpeta, como src/web o docs/API.md")
)

type Service struct {
	pool *pgxpool.Pool
	q    store.Querier
}

func New(pool *pgxpool.Pool, q store.Querier) *Service { return &Service{pool: pool, q: q} }

// Clean deja la ruta como la guarda el índice: sin barras al principio ni al final. La raíz no vale: para todo el proyecto está
// suscribirse a él.
func Clean(p string) (string, error) {
	p = strings.Trim(strings.TrimSpace(p), "/")
	if p == "" || len(p) > MaxPath || !utf8.ValidString(p) || strings.ContainsFunc(p, unicode.IsControl) ||
		path.Clean(p) != p || p == ".." || strings.HasPrefix(p, "../") || p == "." {
		return "", ErrPath
	}
	return p, nil
}

// List son las rutas que sigue la persona en el proyecto.
func (s *Service) List(ctx context.Context, project, user uuid.UUID) ([]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT path FROM path_watches WHERE project_id = $1 AND user_id = $2 ORDER BY path`, project, user)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// Add empieza a seguir una ruta desde tip: de lo anterior no se avisa. Repetirlo no cambia nada.
func (s *Service) Add(ctx context.Context, project, user uuid.UUID, rel string, tip uint64) error {
	rel, err := Clean(rel)
	if err != nil {
		return err
	}
	return s.change(ctx, project, user, func(tx pgx.Tx) error { return insert(ctx, tx, project, user, rel, tip) })
}

// Set deja exactamente paths. Las que ya se seguían conservan por dónde iban.
func (s *Service) Set(ctx context.Context, project, user uuid.UUID, paths []string, tip uint64) error {
	if len(paths) > MaxPerProject {
		return ErrLimit
	}
	want := make([]string, 0, len(paths))
	for _, p := range paths {
		rel, err := Clean(p)
		if err != nil {
			return err
		}
		if !slices.Contains(want, rel) {
			want = append(want, rel)
		}
	}
	return s.change(ctx, project, user, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `DELETE FROM path_watches WHERE project_id = $1 AND user_id = $2 AND NOT path = ANY($3)`, project, user, want); err != nil {
			return err
		}
		for _, rel := range want {
			if err := insert(ctx, tx, project, user, rel, tip); err != nil {
				return err
			}
		}
		return nil
	})
}

// Remove deja de seguir una ruta.
func (s *Service) Remove(ctx context.Context, project, user uuid.UUID, rel string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM path_watches WHERE project_id = $1 AND user_id = $2 AND path = $3`, project, user, strings.Trim(rel, "/"))
	return err
}

func insert(ctx context.Context, tx pgx.Tx, project, user uuid.UUID, rel string, tip uint64) error {
	_, err := tx.Exec(ctx, `INSERT INTO path_watches (project_id, user_id, path, tx) VALUES ($1, $2, $3, $4) ON CONFLICT DO NOTHING`,
		project, user, rel, int64(tip))
	return err
}

// change hace un cambio en las rutas de una persona con los topes comprobados en la misma transacción.
func (s *Service) change(ctx context.Context, project, user uuid.UUID, do func(pgx.Tx) error) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('pathwatch:' || $1::text, 0))`, user); err != nil {
			return err
		}
		if err := do(tx); err != nil {
			return err
		}
		var here, total int
		if err := tx.QueryRow(ctx, `SELECT count(*) FILTER (WHERE project_id = $2), count(*) FROM path_watches WHERE user_id = $1`,
			user, project).Scan(&here, &total); err != nil {
			return err
		}
		if here > MaxPerProject || total > MaxTotal {
			return ErrLimit // deshace la transacción entera
		}
		return nil
	})
}

// Sweep mira los proyectos con rutas seguidas, primero los que llevan más sin mirar.
func (s *Service) Sweep(ctx context.Context) error {
	rows, err := s.pool.Query(ctx, `SELECT project_id FROM path_watches GROUP BY project_id ORDER BY min(checked_at) LIMIT $1`, perSweep)
	if err != nil {
		return err
	}
	projects, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return err
	}
	for _, id := range projects {
		if err := s.check(ctx, id); err != nil {
			slog.Warn("avisos de ruta: no se pudo mirar el proyecto", "proyecto", id, "error", err)
		}
		if _, err := s.pool.Exec(ctx, `UPDATE path_watches SET checked_at = now() WHERE project_id = $1`, id); err != nil {
			return err
		}
	}
	return ctx.Err()
}

type watch struct {
	User uuid.UUID
	Path string
	Tx   int64
}

func (s *Service) check(ctx context.Context, project uuid.UUID) error {
	var upTo int64
	err := s.pool.QueryRow(ctx, `SELECT touch_tip FROM trunk_index_state WHERE project_id = $1`, project).Scan(&upTo)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil // el proyecto aún no tiene índice: se mirará cuando lo tenga
	}
	if err != nil {
		return err
	}
	rows, err := s.pool.Query(ctx, `SELECT user_id, path, tx FROM path_watches WHERE project_id = $1 AND tx < $2`, project, upTo)
	if err != nil {
		return err
	}
	due, err := pgx.CollectRows(rows, pgx.RowToStructByPos[watch])
	if err != nil || len(due) == 0 {
		return err
	}
	p, err := s.q.GetProjectByID(ctx, project)
	if err != nil {
		return err
	}
	readers := notify.NewReader(s.q)
	var failed []error
	for _, w := range due {
		// Los cambios que la propia persona firma o hace no le avisan. El rango «ruta/» … «ruta0» es lo de dentro de la carpeta.
		var n, last int64
		err := s.pool.QueryRow(ctx, `SELECT count(*), coalesce(max(i.tx), 0) FROM trunk_index i, users u
			WHERE u.id = $4 AND i.project_id = $1 AND i.tx > $2 AND i.tx <= $3 AND i.kind <> 'import' -- la historia traída no es novedad
			  AND lower(coalesce(i.human, '')) <> lower(u.handle) AND lower(i.agent) <> lower(u.handle)
			  AND NOT EXISTS (SELECT 1 FROM renamed_names r WHERE r.kind = 'user' AND r.subject = u.id -- ni con un nombre de antes
			      AND r.slug IN (lower(coalesce(i.human, '')), lower(i.agent)))
			  AND EXISTS (SELECT 1 FROM path_touch t WHERE t.project_id = i.project_id AND t.tx = i.tx
			      AND (t.path = $5 OR (t.path ~>=~ ($5 || '/') AND t.path ~<~ ($5 || '0'))))`,
			project, w.Tx, upTo, w.User, w.Path).Scan(&n, &last)
		if err != nil {
			failed = append(failed, err)
			continue
		}
		// Primero se apunta hasta dónde se miró: si el aviso falla se pierde uno, pero no se repite sin fin.
		tag, err := s.pool.Exec(ctx, `UPDATE path_watches SET tx = $4 WHERE project_id = $1 AND user_id = $2 AND path = $3 AND tx = $5`,
			project, w.User, w.Path, upTo, w.Tx)
		if err != nil || tag.RowsAffected() == 0 || n == 0 {
			failed = append(failed, err)
			continue
		}
		failed = append(failed, s.notify(ctx, readers, p, w, n, last))
	}
	return errors.Join(failed...)
}

// notify avisa a una persona, si todavía puede leer el proyecto y su código.
func (s *Service) notify(ctx context.Context, readers *notify.Reader, p store.Project, w watch, n, last int64) error {
	ok, err := readers.UserSees(ctx, w.User, string(notify.KindPath), p.ID)
	if err != nil || !ok {
		return err
	}
	if authz.CodeRestricted() { // con el código cerrado, solo se le dice qué cambió a quien puede llegar a él
		u, err := s.q.GetUser(ctx, w.User)
		if err != nil || !authz.MayReachJigd(ctx, authz.ActorOf(u)) {
			return err
		}
	}
	org, err := s.q.GetOrg(ctx, p.OrgID)
	if err != nil {
		return err
	}
	title, href := Notice(org.Slug+"/"+p.Slug, w.Path, n, last)
	subject := "ruta " + w.Path
	_, err = s.q.BumpRecentNotification(ctx, store.BumpRecentNotificationParams{
		UserID: w.User, ProjectID: &p.ID, Kind: string(notify.KindPath), Subject: subject, Title: title, Href: href, Detail: []byte("{}"),
	})
	if errors.Is(err, pgx.ErrNoRows) {
		_, err = s.q.InsertNotification(ctx, store.InsertNotificationParams{
			UserID: w.User, ProjectID: &p.ID, Kind: string(notify.KindPath), Urgency: string(notify.Immediate), Subject: subject,
			Title: title, Href: href, Detail: []byte("{}"),
		})
	}
	return err
}

// Notice es el título y el enlace del aviso: con un solo cambio, su ficha; con varios, la historia de la ruta.
func Notice(project, rel string, n, last int64) (title, href string) {
	tx := strconv.FormatInt(last, 10)
	if n == 1 {
		return "Cambió «" + rel + "» en " + project + " (@" + tx + ")", "/" + project + "/cambio/" + tx
	}
	segs := strings.Split(rel, "/")
	for i, s := range segs {
		segs[i] = url.PathEscape(s)
	}
	return "Cambió «" + rel + "» en " + project + ": " + strconv.FormatInt(n, 10) + " cambios, el último @" + tx,
		"/" + project + "/historia/" + strings.Join(segs, "/")
}

// Export son las rutas que sigue una persona, para «mis datos». El proyecto va por id: quien arma el archivo decide si todavía
// puede saber cómo se llama.
func Export(ctx context.Context, pool *pgxpool.Pool, user uuid.UUID) ([]byte, error) {
	var out []byte
	err := pool.QueryRow(ctx, `SELECT coalesce(json_agg(json_build_object('proyecto_id', w.project_id, 'ruta', w.path) ORDER BY p.slug, w.path), '[]')
		FROM path_watches w JOIN projects p ON p.id = w.project_id WHERE w.user_id = $1`, user).Scan(&out)
	return out, err
}
