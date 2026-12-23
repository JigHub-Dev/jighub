// Package papelera guarda lo que un agente quita y que de otro modo se perdía para siempre: tarjetas, campos, opciones,
// iteraciones y vistas de un tablero; y etiquetas, hitos, filtros, reglas, repeticiones, plantillas y categorías de un
// proyecto; y tipos de issue y propiedades de una organización. El borrado de una persona sigue siendo definitivo: no pasa
// por aquí.
//
// El servicio que borra llama a Keep dentro de su transacción, antes de borrar: se copian las filas que la base va a
// llevarse (también en cascada) y las referencias que va a dejar vacías, y Restore las devuelve con sus mismos
// identificadores. Lo que se haya vuelto a poner mientras tanto manda: no se pisa. Vaciar la papelera (Purge) es de personas.
package papelera

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/authz"
	"jighub/internal/db"
)

// Kind es qué se quitó.
type Kind string

const (
	BoardItem      Kind = "board_item"
	BoardField     Kind = "board_field"
	BoardOption    Kind = "board_option"
	BoardIteration Kind = "board_iteration"
	BoardView      Kind = "board_view"

	Label              Kind = "label"
	Milestone          Kind = "milestone"
	IssueFilter        Kind = "issue_filter"
	AutomationRule     Kind = "automation_rule"
	RecurringIssue     Kind = "recurring_issue"
	ReplyTemplate      Kind = "reply_template"
	DiscussionCategory Kind = "discussion_category"
	AnalysisReport     Kind = "analysis_report"
	ReleaseAttachment  Kind = "release_attachment"
	ReleaseDraft       Kind = "release_draft"
	// PackageVersion no se copia: la versión sigue en su tabla, marcada, y la guarda y la devuelve internal/packages.
	PackageVersion Kind = "package_version"

	IssueType   Kind = "issue_type"
	OrgProperty Kind = "org_property"
)

var (
	ErrNotFound = errors.New("eso no está en la papelera")
	ErrTaken    = errors.New("no se puede restaurar: ya está otra vez, o hay otro con ese nombre; renombra o quita el nuevo y repite")
	ErrGone     = errors.New("no se puede restaurar: aquello a lo que pertenecía ya no existe")
	ErrPeople   = errors.New("eliminar para siempre lo hace una persona; lo que está en la papelera se puede restaurar")
	// ErrOrgWide es para lo de toda la organización, que no tiene papelera: un agente no lo borra.
	ErrOrgWide = errors.New("lo que es de toda la organización lo borra una persona: pídeselo a quien responde por ti")
)

// part son las filas de table cuya column es la de lo quitado. guard deja fuera, al restaurar, las que apuntan a algo que ya
// no está (`r` es la fila guardada).
type part struct{ table, column, guard string }

// link es una referencia que la base deja vacía al borrar (ON DELETE SET NULL); keys identifica la fila que la tenía.
type link struct {
	table, column string
	keys          []string
	// guard deja sin reponer lo que ya no debe apuntarle (`t` es la fila que se toca, `r` la guardada).
	guard string
}

// spec es cómo se guarda un tipo. parts[0] es la fila principal; las demás se restauran detrás, en orden.
type spec struct {
	name  string // consulta del nombre que enseña la lista; $1 es el identificador
	parts []part
	links []link
}

const (
	valueGuard = `EXISTS (SELECT 1 FROM board_items i WHERE i.id = r.item_id) AND EXISTS (SELECT 1 FROM board_fields f WHERE f.id = r.field_id)
AND (r.option_id IS NULL OR EXISTS (SELECT 1 FROM board_options o WHERE o.id = r.option_id))
AND (r.iteration_id IS NULL OR EXISTS (SELECT 1 FROM board_iterations t WHERE t.id = r.iteration_id))`
	ruleGuard = `EXISTS (SELECT 1 FROM board_fields f WHERE f.id = r.field_id) AND EXISTS (SELECT 1 FROM board_options o WHERE o.id = r.option_id)`
)

var automationKeys = []string{"id"}

var specs = map[Kind]spec{
	BoardItem: {
		name: `SELECT CASE WHEN i.project_id IS NULL THEN i.title ELSE coalesce(p.slug, '') || '#' || i.issue_number END
FROM board_items i LEFT JOIN projects p ON p.id = i.project_id WHERE i.id = $1`,
		parts: []part{{"board_items", "id", ""}, {"board_values", "item_id", valueGuard}},
	},
	BoardField: {
		name: `SELECT name FROM board_fields WHERE id = $1`,
		parts: []part{{"board_fields", "id", ""}, {"board_options", "field_id", ""}, {"board_iterations", "field_id", ""},
			{"board_values", "field_id", valueGuard}, {"board_rules", "field_id", ruleGuard}},
		links: []link{{"automation_rules", "field_id", automationKeys, ""}, {"automation_rules", "option_id", automationKeys, ""}},
	},
	BoardOption: {
		name:  `SELECT f.name || ': ' || o.name FROM board_options o JOIN board_fields f ON f.id = o.field_id WHERE o.id = $1`,
		parts: []part{{"board_options", "id", ""}, {"board_values", "option_id", valueGuard}, {"board_rules", "option_id", ruleGuard}},
		links: []link{{"automation_rules", "option_id", automationKeys, ""}},
	},
	BoardIteration: {
		name:  `SELECT f.name || ': ' || i.title FROM board_iterations i JOIN board_fields f ON f.id = i.field_id WHERE i.id = $1`,
		parts: []part{{"board_iterations", "id", ""}, {"board_values", "iteration_id", valueGuard}},
	},
	BoardView: {
		name:  `SELECT name FROM board_views WHERE id = $1`,
		parts: []part{{"board_views", "id", ""}},
	},
	Label: {
		name:  `SELECT name FROM labels WHERE id = $1`,
		parts: []part{{"labels", "id", ""}, {"label_applications", "label_id", ""}, {"label_merges", "label_id", ""}},
		links: []link{{"automation_rules", "label_id", automationKeys, ""}, {"automation_rules", "add_label_id", automationKeys, ""}},
	},
	Milestone: {
		name:  `SELECT title FROM milestones WHERE id = $1`,
		parts: []part{{"milestones", "id", ""}},
		links: []link{{"issues", "milestone_id", []string{"id"}, ""}, {"proposals", "milestone_id", []string{"id"}, ""}},
	},
	IssueFilter: {
		name: `SELECT name FROM issue_filters WHERE id = $1`,
		parts: []part{{"issue_filters", "id", ""},
			{"issue_filter_alerts", "filter_id", `EXISTS (SELECT 1 FROM users u WHERE u.id = r.user_id)`}},
	},
	AutomationRule: {
		name:  `SELECT trigger || ' → ' || action FROM automation_rules WHERE id = $1`,
		parts: []part{{"automation_rules", "id", ""}},
		links: []link{{"automation_runs", "rule_id", []string{"id"}, ""}},
	},
	RecurringIssue: {
		name:  `SELECT title FROM recurring_issues WHERE id = $1`,
		parts: []part{{"recurring_issues", "id", ""}},
	},
	ReplyTemplate: {
		name:  `SELECT title FROM shared_replies WHERE id = $1`,
		parts: []part{{"shared_replies", "id", ""}},
	},
	DiscussionCategory: {
		name:  `SELECT name FROM discussion_categories WHERE id = $1`,
		parts: []part{{"discussion_categories", "id", ""}},
	},
	AnalysisReport: {
		name:  `SELECT kind || ' ' || tool || CASE WHEN category = '' THEN '' ELSE ' (' || category || ')' END || ' @' || tx FROM analysis_report WHERE id = $1`,
		parts: []part{{"analysis_report", "id", ""}, {"analysis_finding", "report_id", ""}, {"analysis_coverage", "report_id", ""}},
	},
	ReleaseAttachment: {
		name:  `SELECT r.tag || ': ' || a.name FROM release_attachments a JOIN releases r ON r.id = a.release_id WHERE a.id = $1`,
		parts: []part{{"release_attachments", "id", ""}},
	},
	ReleaseDraft: {
		name:  `SELECT tag FROM releases WHERE id = $1`,
		parts: []part{{"releases", "id", ""}, {"release_attachments", "release_id", ""}, {"release_downloads", "release_id", ""}},
		links: []link{{"discussions", "release_id", []string{"id"}, ""}},
	},
	IssueType: {
		name:  `SELECT name FROM issue_types WHERE id = $1`,
		parts: []part{{"issue_types", "id", ""}},
		links: []link{{"issues", "type_id", []string{"id"}, typeGuard}, {"recurring_issues", "type_id", []string{"id"}, typeGuard}},
	},
	OrgProperty: {
		name: `SELECT name FROM org_properties WHERE id = $1`,
		parts: []part{{"org_properties", "id", ""},
			// Un proyecto traspasado mientras tanto no recupera el valor.
			{"project_property_values", "property_id", `EXISTS (SELECT 1 FROM projects p JOIN org_properties o ON o.org_id = p.org_id
WHERE p.id = r.project_id AND o.id = r.property_id)`}},
	},
}

// typeGuard: un tipo solo vuelve a lo que sigue en su organización.
const typeGuard = `EXISTS (SELECT 1 FROM projects p JOIN issue_types y ON y.org_id = p.org_id WHERE p.id = t.project_id AND y.id = r.type_id)`

// linkSource es, para un enlace cuyo identificador no es la columna que se filtra, la columna de la fila principal: un campo
// se lleva también las referencias a sus opciones.
var linkSource = map[Kind]map[string]string{
	BoardField: {"automation_rules.option_id": `SELECT id FROM board_options WHERE field_id = $1`},
}

type stored struct {
	Rows  map[string]json.RawMessage `json:"rows"`
	Links map[string]json.RawMessage `json:"links"`
	Held  int                        `json:"held,omitempty"`
	Bytes int64                      `json:"bytes,omitempty"`
}

// What es lo que se va a borrar. Va en un proyecto, en un tablero o, sin ninguno de los dos, en la organización.
type What struct {
	Kind    Kind
	ID      uuid.UUID
	Org     uuid.UUID
	Project uuid.UUID
	Board   uuid.UUID
	// Held son los bytes de cupo que siguen contados mientras está aquí; Purge los devuelve para que quien llama los libere.
	Held int
	// Bytes es lo que ocupa lo quitado, para que quien tiene un tope de espacio lo siga sumando mientras está aquí.
	Bytes int64
	// Always guarda también lo que quita una persona: para quien puede quitarlo sin poder quitarlo para siempre.
	Always bool
}

// Keep copia lo que se va a borrar, dentro de la transacción tx del borrado, si quien borra no es una persona o w.Always. Bloquea la
// fila principal para que no entre nada que dependa de ella entre la copia y el borrado.
func Keep(ctx context.Context, tx pgx.Tx, by authz.Actor, w What) error {
	if by.IsHuman() && !w.Always {
		return nil
	}
	s, known := specs[w.Kind]
	if !known {
		return fmt.Errorf("papelera: tipo %q sin definir", w.Kind)
	}
	main := s.parts[0]
	var one int
	err := tx.QueryRow(ctx, fmt.Sprintf(`SELECT 1 FROM %s WHERE %s = $1 FOR UPDATE`, main.table, main.column), w.ID).Scan(&one)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil // no hay nada que borrar: lo dice el borrado
	} else if err != nil {
		return err
	}
	var name string
	if err := tx.QueryRow(ctx, s.name, w.ID).Scan(&name); err != nil {
		return err
	}
	data := stored{Rows: map[string]json.RawMessage{}, Links: map[string]json.RawMessage{}, Held: w.Held, Bytes: w.Bytes}
	for _, p := range s.parts {
		var raw []byte
		query := fmt.Sprintf(`SELECT coalesce(jsonb_agg(to_jsonb(x)), '[]'::jsonb) FROM %s x WHERE x.%s = $1`, p.table, p.column)
		if err := tx.QueryRow(ctx, query, w.ID).Scan(&raw); err != nil {
			return err
		}
		data.Rows[p.table] = raw
	}
	for _, l := range s.links {
		name := l.table + "." + l.column
		var pairs []string
		for _, c := range append(slices.Clone(l.keys), l.column) {
			pairs = append(pairs, fmt.Sprintf("'%s', x.%s", c, c))
		}
		which := "= $1"
		if sub := linkSource[w.Kind][name]; sub != "" {
			which = "IN (" + sub + ")"
		}
		query := fmt.Sprintf(`SELECT coalesce(jsonb_agg(jsonb_build_object(%s)), '[]'::jsonb) FROM %s x WHERE x.%s %s`,
			strings.Join(pairs, ", "), l.table, l.column, which)
		var raw []byte
		if err := tx.QueryRow(ctx, query, w.ID).Scan(&raw); err != nil {
			return err
		}
		data.Links[name] = raw
	}
	raw, err := json.Marshal(data)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO trash_entries (org_id, project_id, board_id, kind, name, data, removed_by)
VALUES ($1, $2, $3, $4, $5, $6::jsonb, $7)`, w.Org, orNull(w.Project), orNull(w.Board), string(w.Kind), name, string(raw), by.Handle)
	return err
}

func orNull(id uuid.UUID) *uuid.UUID {
	if id == uuid.Nil {
		return nil
	}
	return &id
}

// Delete borra con del dentro de una transacción; lo que quita quien no es una persona queda antes en la papelera. Las
// consultas de del van por tx, o por el contexto que recibe.
func Delete(ctx context.Context, pool *pgxpool.Pool, by authz.Actor, w What, del func(ctx context.Context, tx pgx.Tx) error) error {
	tx, err := db.Begin(ctx, pool)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	in, end := db.WithTx(ctx, tx)
	defer end()
	if err := Keep(in, tx, by, w); err != nil {
		return err
	}
	if err := del(in, tx); err != nil {
		return err
	}
	return tx.Commit(in)
}

// Scope es la papelera que se mira: la de un tablero, la de un proyecto o, sin ninguno, la de la organización.
type Scope struct{ Org, Project, Board uuid.UUID }

// Entry es una cosa de la papelera.
type Entry struct {
	ID   uuid.UUID
	Kind Kind
	Name string
	By   string
	At   time.Time
	// ItemProject es el proyecto del issue de una tarjeta quitada: quien no lo lee no la ve.
	ItemProject uuid.UUID
	// Owner es el dueño de un filtro propio quitado: nadie más lo ve.
	Owner uuid.UUID
	Held  int
}

// MaxList es cuántas entradas enseña una papelera, las más recientes.
const MaxList = 500

const entryColumns = `id, kind, name, removed_by, removed_at, coalesce(data->'rows'->'board_items'->0->>'project_id', ''),
coalesce(data->'rows'->'issue_filters'->0->>'owner_id', ''), coalesce((data->>'held')::int, 0)`

const inScope = `org_id = $1 AND project_id IS NOT DISTINCT FROM $2 AND board_id IS NOT DISTINCT FROM $3`

func (sc Scope) args(more ...any) []any {
	return append([]any{sc.Org, orNull(sc.Project), orNull(sc.Board)}, more...)
}

func scanEntry(row pgx.Row) (Entry, error) {
	var e Entry
	var kind, project, owner string
	if err := row.Scan(&e.ID, &kind, &e.Name, &e.By, &e.At, &project, &owner, &e.Held); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Entry{}, ErrNotFound
		}
		return Entry{}, err
	}
	e.Kind = Kind(kind)
	e.ItemProject, _ = uuid.Parse(project)
	e.Owner, _ = uuid.Parse(owner)
	return e, nil
}

// List son las entradas de la papelera, de la más reciente a la más antigua.
func List(ctx context.Context, pool *pgxpool.Pool, sc Scope) ([]Entry, error) {
	rows, err := pool.Query(ctx, fmt.Sprintf(`SELECT %s FROM trash_entries WHERE %s ORDER BY removed_at DESC, id LIMIT %d`, entryColumns, inScope, MaxList), sc.args()...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Entry{}
	for rows.Next() {
		e, err := scanEntry(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// Get es una entrada.
func Get(ctx context.Context, pool *pgxpool.Pool, sc Scope, id uuid.UUID) (Entry, error) {
	return scanEntry(pool.QueryRow(ctx, fmt.Sprintf(`SELECT %s FROM trash_entries WHERE %s AND id = $4`, entryColumns, inScope), sc.args(id)...))
}

// Purge elimina para siempre una entrada; solo una persona.
func Purge(ctx context.Context, pool *pgxpool.Pool, sc Scope, id uuid.UUID, by authz.Actor) (Entry, error) {
	if !by.IsHuman() {
		return Entry{}, ErrPeople
	}
	return scanEntry(pool.QueryRow(ctx, fmt.Sprintf(`DELETE FROM trash_entries WHERE %s AND id = $4 RETURNING %s`, inScope, entryColumns), sc.args(id)...))
}

// Restore devuelve lo quitado a su sitio y lo saca de la papelera, todo o nada. El permiso lo comprueba quien llama.
func Restore(ctx context.Context, pool *pgxpool.Pool, sc Scope, id uuid.UUID) (Entry, error) {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return Entry{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	e, err := scanEntry(tx.QueryRow(ctx, fmt.Sprintf(`SELECT %s FROM trash_entries WHERE %s AND id = $4 FOR UPDATE`, entryColumns, inScope), sc.args(id)...))
	if err != nil {
		return Entry{}, err
	}
	s, known := specs[e.Kind]
	if !known {
		return Entry{}, fmt.Errorf("papelera: tipo %q sin definir", e.Kind)
	}
	var raw []byte
	if err := tx.QueryRow(ctx, `SELECT data FROM trash_entries WHERE id = $1`, id).Scan(&raw); err != nil {
		return Entry{}, err
	}
	var data stored
	if err := json.Unmarshal(raw, &data); err != nil {
		return Entry{}, err
	}
	for i, p := range s.parts {
		cols, n, err := columnsOf(data.Rows[p.table])
		if err != nil {
			return Entry{}, err
		}
		if n == 0 {
			if i == 0 {
				return Entry{}, ErrGone
			}
			continue
		}
		query := fmt.Sprintf(`INSERT INTO %[1]s (%[2]s) SELECT %[2]s FROM jsonb_populate_recordset(NULL::%[1]s, $1::jsonb) r`, p.table, cols)
		if i > 0 {
			if p.guard != "" {
				query += " WHERE " + p.guard
			}
			query += " ON CONFLICT DO NOTHING"
		}
		if _, err := tx.Exec(ctx, query, string(data.Rows[p.table])); err != nil {
			return Entry{}, restoreError(err)
		}
	}
	for _, l := range s.links {
		rows := data.Links[l.table+"."+l.column]
		if len(rows) == 0 {
			continue
		}
		same := make([]string, len(l.keys))
		for i, k := range l.keys {
			same[i] = fmt.Sprintf("t.%s = r.%s", k, k)
		}
		query := fmt.Sprintf(`UPDATE %[1]s t SET %[2]s = r.%[2]s FROM jsonb_populate_recordset(NULL::%[1]s, $1::jsonb) r WHERE %[3]s AND t.%[2]s IS NULL`,
			l.table, l.column, strings.Join(same, " AND "))
		if l.guard != "" {
			query += " AND " + l.guard
		}
		if _, err := tx.Exec(ctx, query, string(rows)); err != nil {
			return Entry{}, restoreError(err)
		}
	}
	if _, err := tx.Exec(ctx, `DELETE FROM trash_entries WHERE id = $1`, id); err != nil {
		return Entry{}, err
	}
	return e, tx.Commit(ctx)
}

// columnsOf son las columnas que traen las filas guardadas, listas para el INSERT: una columna añadida después toma su valor
// por omisión.
func columnsOf(raw json.RawMessage) (string, int, error) {
	if len(raw) == 0 {
		return "", 0, nil
	}
	var rows []map[string]json.RawMessage
	if err := json.Unmarshal(raw, &rows); err != nil {
		return "", 0, err
	}
	if len(rows) == 0 {
		return "", 0, nil
	}
	names := make([]string, 0, len(rows[0]))
	for k := range rows[0] {
		names = append(names, pgx.Identifier{k}.Sanitize())
	}
	slices.Sort(names)
	return strings.Join(names, ", "), len(rows), nil
}

func restoreError(err error) error {
	var pg *pgconn.PgError
	if errors.As(err, &pg) {
		switch pg.Code {
		case "23505":
			return ErrTaken
		case "23503", "23514":
			return ErrGone
		}
	}
	return err
}
