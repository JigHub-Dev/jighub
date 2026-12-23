package boards

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/db"
	"jighub/internal/papelera"
	"jighub/internal/store"
)

// ErrLosesValues: el borrado se llevaría valores puestos y no vino confirmado con cuántos son.
var ErrLosesValues = errors.New("borrar esto quita valores puestos en los ítems")

// Part es lo que se puede borrar de los campos de un tablero.
type Part int

const (
	PartField Part = iota
	PartOption
	PartIteration
)

var partLocks = [...]string{
	PartField:     `SELECT 1 FROM board_fields WHERE board_id = $1 AND id = $2 FOR UPDATE`,
	PartOption:    `SELECT 1 FROM board_options o JOIN board_fields f ON f.id = o.field_id WHERE f.board_id = $1 AND o.id = $2 FOR UPDATE OF o`,
	PartIteration: `SELECT 1 FROM board_iterations i JOIN board_fields f ON f.id = i.field_id WHERE f.board_id = $1 AND i.id = $2 FOR UPDATE OF i`,
}

var partMissing = [...]error{PartField: ErrField, PartOption: ErrOption, PartIteration: ErrIteration}

var partTrash = [...]papelera.Kind{PartField: papelera.BoardField, PartOption: papelera.BoardOption, PartIteration: papelera.BoardIteration}

// DeleteConfirmed borra un campo, opción o iteración. La base borra en cascada los valores de los ítems, archivados
// incluidos: si hay alguno, solo borra con confirm igual a cuántos son; con confirm distinto de ese número tampoco. En los
// dos casos devuelve el número con ErrLosesValues y no cambia nada. La fila se bloquea antes de contar, así que no entra un
// valor entre el recuento y el borrado. Lo que borra un agente queda en la papelera del tablero.
func (s *Service) DeleteConfirmed(ctx context.Context, b Board, by authz.Actor, part Part, id uuid.UUID, confirm *int) (int, error) {
	if err := s.open(b); err != nil {
		return 0, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	in, end := db.WithTx(ctx, tx)
	defer end()
	var one, values int
	if err := tx.QueryRow(in, partLocks[part], b.ID, id).Scan(&one); errors.Is(err, pgx.ErrNoRows) {
		return 0, partMissing[part]
	} else if err != nil {
		return 0, err
	}
	if err := tx.QueryRow(in, `SELECT count(*) FROM board_values v JOIN board_items i ON i.id = v.item_id
WHERE i.board_id = $1 AND (v.field_id = $2 OR v.option_id = $2 OR v.iteration_id = $2)`, b.ID, id).Scan(&values); err != nil {
		return 0, err
	}
	if confirm == nil && values > 0 || confirm != nil && *confirm != values {
		return values, ErrLosesValues
	}
	if err := papelera.Keep(in, tx, by, papelera.What{Kind: partTrash[part], ID: id, Org: b.OrgID, Board: b.ID}); err != nil {
		return values, err
	}
	q := store.New(tx)
	switch part {
	case PartField:
		err = q.DeleteBoardField(in, store.DeleteBoardFieldParams{BoardID: b.ID, ID: id})
	case PartOption:
		err = q.DeleteBoardOption(in, id)
	case PartIteration:
		err = q.DeleteBoardIteration(in, id)
	}
	if err != nil {
		return values, err
	}
	if part == PartField {
		if err := q.TouchBoard(in, b.ID); err != nil {
			return values, err
		}
	}
	return values, tx.Commit(in)
}
