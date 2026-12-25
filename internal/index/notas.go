package index

// Las notas largas de cada cambio se guardan para poder buscar en ellas (codesearch/changes.go). El registro de jig solo dice
// si las tiene; el texto se pide con `show`, unos pocos cambios por pasada, así que también se rellena lo que ya estaba.

import (
	"context"
	"log/slog"
	"strings"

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

// RefreshNotes guarda las notas de los cambios que las tienen y aún no están. La pasada se reparte entre los proyectos, de cada
// uno los más nuevos primero: lo que a uno le falte no deja sin sitio a los demás. Dice cuántos miró.
func RefreshNotes(ctx context.Context, pool *pgxpool.Pool, jd Shower) (int, error) {
	ctx = tapado.ComoSistema(ctx) // lo que se guarda es de todos; se tapa al enseñarlo
	// Un proyecto en duda o desenlazado no se mira: su nombre de jig puede ser hoy otro.
	rows, err := pool.Query(ctx, `SELECT project_id, jigd_project, tx FROM (
		SELECT i.project_id, p.jigd_project, i.tx, row_number() OVER (PARTITION BY i.project_id ORDER BY i.tx DESC) AS turno
		FROM trunk_index i JOIN projects p ON p.id = i.project_id
		WHERE i.has_notes AND p.jigd_doubt_ms IS NULL AND p.jigd_unlinked_name IS NULL
		  AND NOT EXISTS (SELECT 1 FROM trunk_notes n WHERE n.project_id = i.project_id AND n.tx = i.tx)
		) pendientes ORDER BY turno, tx DESC LIMIT $1`, notesBatch)
	if err != nil {
		return 0, err
	}
	pending, err := pgx.CollectRows(rows, pgx.RowToStructByPos[pendingNotes])
	if err != nil {
		return 0, err
	}
	done, fails := 0, map[uuid.UUID]int{}
	for _, p := range pending {
		if err := ctx.Err(); err != nil {
			return done, err
		}
		if fails[p.Project] >= notesFails {
			continue
		}
		show, err := jd.Show(ctx, p.Jig, uint64(p.Tx))
		if err != nil && !jigd.IsNotFound(err) {
			fails[p.Project]++
			slog.Warn("notas de los cambios: no se pudo leer", "proyecto", p.Project, "cambio", p.Tx, "error", err)
			continue
		}
		text := ""
		if n := show.AgentSays.Notes; err == nil && n != nil {
			text = SearchableNotes(n.Text)
		}
		if _, err := pool.Exec(ctx, `INSERT INTO trunk_notes (project_id, tx, notes) VALUES ($1, $2, $3) ON CONFLICT DO NOTHING`,
			p.Project, p.Tx, text); err != nil {
			return done, err
		}
		done++
	}
	return done, nil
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
