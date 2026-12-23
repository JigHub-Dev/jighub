package community

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"
)

// Límites de una colección.
const (
	MaxCollectionTitle = 80
	MaxCollectionDesc  = 500
	MaxCollectionItems = 60
)

var (
	collectionSlugRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,59}$`)
	topicRe          = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{1,29}$`)
)

// ValidTopic dice si el texto es un tema bien escrito (el de NormalizeTopics: minúsculas, números, guiones y puntos, de 2 a 30).
func ValidTopic(t string) bool { return topicRe.MatchString(t) }

// ValidCollectionSlug dice si es una dirección válida para una colección.
func ValidCollectionSlug(s string) bool { return collectionSlugRe.MatchString(s) && s != "nueva" }

// CollectionSlug deriva una dirección del título; si del título no sale ninguna, «coleccion».
func CollectionSlug(title string) string {
	if out := titleSlug(title); out != "" {
		return out
	}
	return "coleccion"
}

// titleSlug son minúsculas sin acentos, guiones entre palabras y hasta 60 caracteres; vacío si no queda una dirección usable
// (menos de dos caracteres, o «nueva», que es una ruta).
func titleSlug(title string) string {
	folded, _, _ := transform.String(transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC), strings.ToLower(title))
	var b strings.Builder
	dash := false
	for _, r := range folded {
		switch {
		case r >= 'a' && r <= 'z' || r >= '0' && r <= '9':
			b.WriteRune(r)
			dash = false
		case !dash && b.Len() > 0:
			b.WriteByte('-')
			dash = true
		}
	}
	out := strings.Trim(b.String(), "-")
	if len(out) > 60 {
		out = strings.Trim(out[:60], "-")
	}
	if len(out) < 2 || out == "nueva" {
		return ""
	}
	return out
}

// Collection es una colección curada. OrgID nulo es de la administración de la instalación.
type Collection struct {
	ID          uuid.UUID
	Slug        string
	Title       string
	Description string
	OrgID       *uuid.UUID
	OrgSlug     string
	OrgName     string
	N           int // proyectos que hoy se pueden mostrar (públicos y listados)
	Total       int // proyectos guardados, se muestren o no
	UpdatedAt   time.Time
}

const collectionSelect = `
SELECT c.id, c.slug, c.title, c.description, c.org_id, coalesce(o.slug, ''), coalesce(o.name, ''), c.updated_at,
       (SELECT count(*) FROM collection_items i JOIN projects p ON p.id = i.project_id WHERE i.collection_id = c.id AND p.visibility = 'public' AND p.listed),
       (SELECT count(*) FROM collection_items i WHERE i.collection_id = c.id)
FROM collections c LEFT JOIN organizations o ON o.id = c.org_id`

func scanCollection(row pgx.Row) (Collection, error) {
	var c Collection
	err := row.Scan(&c.ID, &c.Slug, &c.Title, &c.Description, &c.OrgID, &c.OrgSlug, &c.OrgName, &c.UpdatedAt, &c.N, &c.Total)
	return c, err
}

// Collections lista todas las colecciones, las que tienen más proyectos que mostrar primero.
func (s *Service) Collections(ctx context.Context) ([]Collection, error) {
	rows, err := s.pool.Query(ctx, collectionSelect+` ORDER BY 9 DESC, c.title`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Collection
	for rows.Next() {
		c, err := scanCollection(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// CollectionBySlug devuelve una colección por su dirección.
func (s *Service) CollectionBySlug(ctx context.Context, slug string) (Collection, error) {
	c, err := scanCollection(s.pool.QueryRow(ctx, collectionSelect+` WHERE c.slug = $1`, slug))
	if errors.Is(err, pgx.ErrNoRows) {
		return c, ErrNotFound
	}
	return c, err
}

// CollectionProjects son los proyectos de una colección que hoy se pueden mostrar (públicos y listados), en el orden de la lista.
func (s *Service) CollectionProjects(ctx context.Context, id uuid.UUID) ([]uuid.UUID, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT i.project_id FROM collection_items i JOIN projects p ON p.id = i.project_id
		WHERE i.collection_id = $1 AND p.visibility = 'public' AND p.listed ORDER BY i.position`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []uuid.UUID
	for rows.Next() {
		var pid uuid.UUID
		if err := rows.Scan(&pid); err != nil {
			return nil, err
		}
		out = append(out, pid)
	}
	return out, rows.Err()
}

// CollectionRefs son todas las entradas guardadas como `org/proyecto`, para pintar el editor.
func (s *Service) CollectionRefs(ctx context.Context, id uuid.UUID) ([]string, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT o.slug || '/' || p.slug FROM collection_items i JOIN projects p ON p.id = i.project_id JOIN organizations o ON o.id = p.org_id
		WHERE i.collection_id = $1 ORDER BY i.position`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var r string
		if err := rows.Scan(&r); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// resolveRefs convierte líneas `org/proyecto` en ids. Cada una debe ser un proyecto público listado en Explorar.
func (s *Service) resolveRefs(ctx context.Context, refs []string) ([]uuid.UUID, error) {
	var ids []uuid.UUID
	seen := map[uuid.UUID]bool{}
	for _, ref := range refs {
		org, proj, ok := strings.Cut(strings.ToLower(strings.TrimSpace(ref)), "/")
		if !ok || org == "" || proj == "" {
			return nil, userError("«" + ref + "» no es un proyecto: se escribe organización/proyecto")
		}
		var id uuid.UUID
		err := s.pool.QueryRow(ctx, `
			SELECT p.id FROM projects p JOIN organizations o ON o.id = p.org_id
			WHERE o.slug = $1 AND jighub_clave(p.slug) = jighub_clave($2) AND p.visibility = 'public' AND p.listed`, org, proj).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, userError("«" + ref + "» no existe o no es un proyecto público que aparezca en el inicio")
		}
		if err != nil {
			return nil, err
		}
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	if len(ids) > MaxCollectionItems {
		return nil, userError("una colección admite hasta 60 proyectos")
	}
	return ids, nil
}

// SaveCollection crea (c.ID cero) o actualiza una colección. En una actualización la dirección y el dueño no cambian. Quién puede
// hacerlo lo decide la capa web.
func (s *Service) SaveCollection(ctx context.Context, c Collection, refs []string, by uuid.UUID) (Collection, error) {
	c.Title, c.Description = strings.TrimSpace(c.Title), strings.TrimSpace(c.Description)
	if c.Title == "" || len([]rune(c.Title)) > MaxCollectionTitle {
		return c, userError("el título es obligatorio y admite hasta 80 caracteres")
	}
	if len([]rune(c.Description)) > MaxCollectionDesc {
		return c, userError("la descripción admite hasta 500 caracteres")
	}
	ids, err := s.resolveRefs(ctx, refs)
	if err != nil {
		return c, err
	}
	if c.OrgID != nil { // una colección se ve en Explorar con el nombre de su organización: una privada no la publica
		var private bool
		if err := s.pool.QueryRow(ctx, `SELECT private FROM organizations WHERE id = $1`, *c.OrgID).Scan(&private); err != nil {
			return c, err
		}
		if private {
			return c, userError("esta organización es privada: no puede tener colecciones públicas")
		}
	}
	create := c.ID == uuid.Nil
	if create {
		c.Slug = strings.TrimSpace(strings.ToLower(c.Slug))
		if c.Slug == "" {
			c.Slug = CollectionSlug(c.Title)
		}
		if !ValidCollectionSlug(c.Slug) {
			return c, userError("la dirección admite de 2 a 60 letras minúsculas sin acentos, números y guiones, y no puede ser «nueva»")
		}
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return c, err
	}
	defer tx.Rollback(ctx)
	if create {
		err = tx.QueryRow(ctx, `INSERT INTO collections (slug, org_id, title, description, created_by) VALUES ($1, $2, $3, $4, $5) RETURNING id`,
			c.Slug, c.OrgID, c.Title, c.Description, by).Scan(&c.ID)
	} else {
		var tag pgconn.CommandTag
		tag, err = tx.Exec(ctx, `UPDATE collections SET title = $2, description = $3, updated_at = now() WHERE id = $1`, c.ID, c.Title, c.Description)
		if err == nil && tag.RowsAffected() == 0 {
			return c, ErrNotFound
		}
	}
	var pe *pgconn.PgError
	if errors.As(err, &pe) && pe.Code == "23505" {
		return c, userError("esa dirección ya la usa otra colección")
	}
	if err != nil {
		return c, err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM collection_items WHERE collection_id = $1`, c.ID); err != nil {
		return c, err
	}
	for i, id := range ids {
		if _, err := tx.Exec(ctx, `INSERT INTO collection_items (collection_id, project_id, position) VALUES ($1, $2, $3)`, c.ID, id, i); err != nil {
			return c, err
		}
	}
	return c, tx.Commit(ctx)
}

// DeleteCollection borra una colección y su lista.
func (s *Service) DeleteCollection(ctx context.Context, id uuid.UUID) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM collections WHERE id = $1`, id)
	return err
}
