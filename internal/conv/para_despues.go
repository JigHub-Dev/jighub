package conv

// «Para después»: discusiones y páginas de la wiki que una cuenta aparta para leerlas luego. Es de quien las guarda: nadie más
// lo ve, no avisa a nadie y no cambia nada del proyecto. No comprueba permisos: quien llama ya sabe que la cuenta lee el
// proyecto y, al listar, decide proyecto por proyecto con authz y SavedLaterShown.

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/db"
	"jighub/internal/idioma"
	"jighub/internal/secciones"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// SavedLaterMax es lo más que una cuenta guarda de un proyecto.
const SavedLaterMax = 200

// Las clases de lo que se guarda.
const (
	SavedDiscussion = "discussion"
	SavedWikiPage   = "wiki"
)

var (
	// ErrSavedLaterMissing es una discusión o una página que no está o que está oculta.
	ErrSavedLaterMissing = idioma.NuevoError(textos.IssuesDConvNadaQueGuardar)
	// ErrSavedLaterFull es el tope por proyecto.
	ErrSavedLaterFull = idioma.NuevoError(counted(textos.IssuesDConvGuardadosLleno, SavedLaterMax))
)

// SavedLaterItem es algo guardado. De una discusión, Number es su número; de una página, Slug es su dirección.
type SavedLaterItem struct {
	Project     uuid.UUID
	Kind        string
	Number      int32
	Slug, Title string
	At          time.Time
}

// SavedLaterShown dice si lo guardado de p se puede enseñar: nada de un proyecto apartado (cuarentena, en duda, cerrado) ni de
// una sección apagada.
func SavedLaterShown(p store.Project, kind string) bool {
	section := secciones.Discussions
	if kind == SavedWikiPage {
		section = secciones.Wiki
	}
	return !authz.Hidden(p) && !secciones.Off(p, section)
}

// Las direcciones de una página, la actual y las viejas, sin mirar si sigue a la vista: con ellas se quita.
const savedPageIDs = `SELECT id FROM wiki_pages WHERE project_id = $1 AND (slug = $3
	OR id IN (SELECT page_id FROM wiki_aliases WHERE project_id = $1 AND slug = $3))`

// SaveLater guarda (on) o quita la discusión número key o la página de dirección key. Es idempotente. Lo oculto y lo borrado
// no se guardan; quitar vale siempre.
func (s *Service) SaveLater(ctx context.Context, project, userID uuid.UUID, kind, key string, on bool) error {
	var column, find string
	var arg any = key
	switch kind {
	case SavedDiscussion:
		n, err := strconv.ParseInt(key, 10, 32)
		if err != nil {
			return ErrSavedLaterMissing
		}
		arg, column = int32(n), "discussion_id"
		if !on {
			_, err = s.pool.Exec(ctx, `DELETE FROM saved_later WHERE user_id = $2 AND discussion_id IN
				(SELECT id FROM discussions WHERE project_id = $1 AND number = $3)`, project, userID, arg)
			return err
		}
		find = `SELECT id FROM discussions WHERE project_id = $1 AND number = $2 AND NOT hidden`
	case SavedWikiPage:
		column = "page_id"
		if !on {
			_, err := s.pool.Exec(ctx, `DELETE FROM saved_later WHERE user_id = $2 AND page_id IN (`+savedPageIDs+`)`, project, userID, arg)
			return err
		}
		find = `SELECT p.id FROM wiki_pages p WHERE p.project_id = $1 AND p.deleted_at IS NULL
			AND (p.slug = $2 OR p.id IN (SELECT page_id FROM wiki_aliases WHERE project_id = $1 AND slug = $2))
			AND NOT EXISTS (SELECT 1 FROM conv_moderation m WHERE m.comment_id = p.comment_id AND m.kind = 'hidden')
			ORDER BY (p.slug = $2) DESC LIMIT 1`
	default:
		return ErrSavedLaterMissing
	}
	var id uuid.UUID
	err := s.pool.QueryRow(ctx, find, project, arg).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrSavedLaterMissing
	}
	if err != nil {
		return err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	// Los guardados a la vez de una cuenta en el proyecto van de uno en uno: el tope se cuenta sobre lo ya confirmado.
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, "para-despues:"+project.String()+":"+userID.String()); err != nil {
		return err
	}
	var has bool
	var total int
	if err := tx.QueryRow(ctx, `SELECT coalesce(bool_or(`+column+` = $3), false), count(*) FROM saved_later
		WHERE project_id = $1 AND user_id = $2`, project, userID, id).Scan(&has, &total); err != nil {
		return err
	}
	if has {
		return nil
	}
	if total >= SavedLaterMax {
		return ErrSavedLaterFull
	}
	if _, err := tx.Exec(ctx, `INSERT INTO saved_later (project_id, user_id, `+column+`) VALUES ($1, $2, $3) ON CONFLICT DO NOTHING`,
		project, userID, id); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// IsSavedLater dice si la cuenta tiene guardada esa discusión (key, su número) o esa página (key, su dirección actual).
func (s *Service) IsSavedLater(ctx context.Context, project, userID uuid.UUID, kind, key string) (bool, error) {
	query := `SELECT EXISTS (SELECT 1 FROM saved_later f JOIN discussions d ON d.id = f.discussion_id
		WHERE f.project_id = $1 AND f.user_id = $2 AND d.number::text = $3)`
	if kind == SavedWikiPage {
		query = `SELECT EXISTS (SELECT 1 FROM saved_later f JOIN wiki_pages p ON p.id = f.page_id
			WHERE f.project_id = $1 AND f.user_id = $2 AND p.slug = $3 AND p.deleted_at IS NULL)`
	}
	var on bool
	err := db.Joined{Pool: s.pool}.QueryRow(ctx, query, project, userID, key).Scan(&on)
	return on, err
}

// MySavedLater es todo lo que la cuenta guardó y sigue a la vista, lo último primero. Qué proyectos puede leer lo decide
// quien llama; en modo cloud el contexto tiene que ver las organizaciones de todos (rls).
func (s *Service) MySavedLater(ctx context.Context, userID uuid.UUID) ([]SavedLaterItem, error) {
	rows, err := s.pool.Query(ctx, `SELECT d.project_id, 'discussion', d.number, '', d.title, f.created_at FROM saved_later f
		JOIN discussions d ON d.id = f.discussion_id AND d.project_id = f.project_id
		WHERE f.user_id = $1 AND NOT d.hidden
		UNION ALL SELECT p.project_id, 'wiki', p.number, p.slug, p.title, f.created_at FROM saved_later f
		JOIN wiki_pages p ON p.id = f.page_id
		WHERE f.user_id = $1 AND p.deleted_at IS NULL
		AND NOT EXISTS (SELECT 1 FROM conv_moderation m WHERE m.comment_id = p.comment_id AND m.kind = 'hidden')
		ORDER BY 6 DESC LIMIT 1000`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SavedLaterItem
	for rows.Next() {
		var x SavedLaterItem
		if err := rows.Scan(&x.Project, &x.Kind, &x.Number, &x.Slug, &x.Title, &x.At); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}
