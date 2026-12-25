package index

// Las notas largas de cada cambio se guardan para poder buscar en ellas (codesearch/changes.go). El registro de jig solo dice
// si las tiene; el texto se pide con `show`, unos pocos cambios por pasada, así que también se rellena lo que ya estaba.

import (
	"context"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/claves"
	"jighub/internal/jigd"
	"jighub/internal/tapado"
)

const (
	// MaxNotes es lo que se guarda y se busca de las notas de un cambio.
	MaxNotes   = 16 << 10
	notesBatch = 200 // cambios por pasada, entre todos los proyectos
	notesFails = 3   // fallos tras los que un proyecto se deja para la siguiente
)

// Shower es lo que hace falta de jig.
type Shower interface {
	Show(ctx context.Context, project string, tx uint64) (jigd.Show, error)
}

type pendingNotes struct {
	Project uuid.UUID
	Jig     string
	Tx      int64
}

// notesReview es cada cuánto se vuelven a mirar todos los cambios, también los de antes de donde quedó cada proyecto.
const notesReview = 6 * time.Hour

// Notes guarda las notas de los cambios. Recuerda hasta dónde está completo cada proyecto, para no cruzar toda la historia en
// cada pasada: solo se miran los que avanzaron desde entonces.
type Notes struct {
	Pool *pgxpool.Pool
	JD   Shower

	done map[uuid.UUID]int64 // hasta qué cambio indexado no falta ninguna
	full time.Time           // cuándo se empezó a recordar
}

// Refresh es una pasada: RefreshNotes de los proyectos con algo nuevo. No se llama dos veces a la vez.
func (n *Notes) Refresh(ctx context.Context) (int, error) {
	if time.Since(n.full) >= notesReview {
		n.done, n.full = map[uuid.UUID]int64{}, time.Now()
	}
	rows, err := n.Pool.Query(ctx, `SELECT s.project_id, s.indexed_tip FROM trunk_index_state s JOIN projects p ON p.id = s.project_id
		WHERE p.jigd_doubt_ms IS NULL AND p.jigd_unlinked_name IS NULL`)
	if err != nil {
		return 0, err
	}
	type tip struct {
		Project uuid.UUID
		Tx      int64
	}
	tips, err := pgx.CollectRows(rows, pgx.RowToStructByPos[tip])
	if err != nil {
		return 0, err
	}
	var ids []uuid.UUID
	var since []int64
	kept := map[uuid.UUID]int64{} // lo de un proyecto que ya no está, o en duda, se olvida
	for _, t := range tips {
		done, ok := n.done[t.Project]
		if ok {
			kept[t.Project] = done
		}
		if ok && done == t.Tx {
			continue
		}
		if done > t.Tx { // el índice se rehízo
			done = 0
		}
		ids, since = append(ids, t.Project), append(since, done)
	}
	n.done = kept
	if len(ids) == 0 {
		return 0, nil
	}
	left, saved, err := refreshNotes(ctx, n.Pool, n.JD, ids, since)
	if err != nil || len(left) >= notesBatch { // puede faltar algo de cualquiera: la próxima vuelve a mirar desde donde estaba
		return saved, err
	}
	for _, t := range tips {
		if !left[t.Project] {
			n.done[t.Project] = t.Tx
		}
	}
	return saved, nil
}

// refreshNotes guarda las notas que faltan de esos proyectos, en los cambios posteriores a since. La pasada se reparte entre los
// proyectos, de cada uno los más nuevos primero: lo que a uno le falte no deja sin sitio a los demás. left son aquellos
// a los que puede quedarles alguna; done, cuántas guardó.
func refreshNotes(ctx context.Context, pool *pgxpool.Pool, jd Shower, ids []uuid.UUID, since []int64) (left map[uuid.UUID]bool, done int, err error) {
	ctx = tapado.ComoSistema(ctx) // lo que se guarda es de todos; se tapa al enseñarlo
	// Un proyecto en duda o desenlazado no se mira: su nombre de jig puede ser hoy otro.
	rows, err := pool.Query(ctx, `SELECT project_id, jigd_project, tx FROM (
		SELECT i.project_id, p.jigd_project, i.tx, row_number() OVER (PARTITION BY i.project_id ORDER BY i.tx DESC) AS turno
		FROM unnest($2::uuid[], $3::bigint[]) AS d(id, desde) JOIN projects p ON p.id = d.id JOIN trunk_index i ON i.project_id = p.id AND i.tx > d.desde
		WHERE i.has_notes AND p.jigd_doubt_ms IS NULL AND p.jigd_unlinked_name IS NULL
		  AND NOT EXISTS (SELECT 1 FROM trunk_notes n WHERE n.project_id = i.project_id AND n.tx = i.tx)
		) pendientes ORDER BY turno, tx DESC LIMIT $1`, notesBatch, ids, since)
	if err != nil {
		return nil, 0, err
	}
	pending, err := pgx.CollectRows(rows, pgx.RowToStructByPos[pendingNotes])
	if err != nil {
		return nil, 0, err
	}
	left = map[uuid.UUID]bool{}
	if len(pending) == notesBatch { // con la tanda llena, a cualquiera de los que salen
		for _, p := range pending {
			left[p.Project] = true
		}
	}
	fails := map[uuid.UUID]int{}
	for _, p := range pending {
		if err := ctx.Err(); err != nil {
			return left, done, err
		}
		if fails[p.Project] >= notesFails { // ya está en left
			continue
		}
		show, err := jd.Show(ctx, p.Jig, uint64(p.Tx))
		if err != nil && !jigd.IsNotFound(err) {
			fails[p.Project]++
			left[p.Project] = true
			slog.Warn("notas de los cambios: no se pudo leer", "proyecto", p.Project, "cambio", p.Tx, "error", err)
			continue
		}
		text := ""
		if n := show.AgentSays.Notes; err == nil && n != nil {
			text = SearchableNotes(n.Text)
		}
		if _, err := pool.Exec(ctx, `INSERT INTO trunk_notes (project_id, tx, notes) VALUES ($1, $2, $3) ON CONFLICT DO NOTHING`,
			p.Project, p.Tx, text); err != nil {
			return left, done, err
		}
		done++
	}
	return left, done, nil
}

// SearchableNotes es lo que se guarda de unas notas: con las claves reconocidas tapadas (así buscar una no la encuentra), sin lo
// que PostgreSQL no admite y hasta MaxNotes. Si tienen demasiadas claves no se guarda nada.
func SearchableNotes(text string) string {
	text = strings.ReplaceAll(strings.ToValidUTF8(strings.ReplaceAll(text, "\r\n", "\n"), ""), "\x00", "")
	masked, ok := claves.RedactFile(text)
	if !ok {
		return ""
	}
	if len(masked) > MaxNotes {
		masked = strings.ToValidUTF8(masked[:MaxNotes], "")
	}
	return masked
}
