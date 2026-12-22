package boards

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/store"
)

// Orden manual de los ítems.
//
// Cada ítem tiene una posición decimal (`board_items.position`) y el orden manual del tablero es el de esas posiciones, el mismo
// en la tabla («Orden manual»), en las columnas del tablero de tarjetas y en las filas de la hoja de ruta. Para reordenar, quien
// llama no manda una posición ni un número de fila (que dependen de lo que cada pantalla tenía filtrado y de lo que otra persona
// moviera mientras tanto): nombra un **ancla**, el ítem que debe quedar justo después o justo antes, y el servidor calcula la
// posición entre el ancla y su vecino real, con el tablero bloqueado. Dos personas que mueven a la vez cambian solo lo suyo, y
// un ancla que alguien quitó entretanto no hace fallar el movimiento: el ítem conserva su sitio.

// minGap es la separación mínima entre dos posiciones vecinas; por debajo se renumera el tablero entero (de 1024 en 1024).
const minGap = 1e-6

// Placement es un movimiento de un ítem: cambiar el valor de un campo, colocarlo en el orden manual, o las dos cosas.
type Placement struct {
	ItemID uuid.UUID

	// SetValue cambia el valor de FieldID a Value (vacío lo quita). Sin SetValue el valor no se toca.
	SetValue bool
	FieldID  uuid.UUID
	Value    string

	// Before es el ítem que debe quedar justo después del movido; After, el que debe quedar justo antes. Si se dan los dos manda
	// Before, y si el ancla ya no existe se prueba con el otro. Ninguno deja el ítem donde estaba.
	Before uuid.UUID
	After  uuid.UUID
}

// Place aplica el movimiento en una sola transacción.
func (s *Service) Place(ctx context.Context, b Board, p Placement, by string) error {
	if err := s.open(b); err != nil {
		return err
	}
	if _, err := s.q.GetBoardItem(ctx, store.GetBoardItemParams{BoardID: b.ID, ID: p.ItemID}); err != nil {
		return ErrItem
	}
	if p.Before == p.ItemID || p.After == p.ItemID {
		return ErrAnchor
	}
	var f store.BoardField
	if p.SetValue {
		var err error
		if f, err = s.q.GetBoardField(ctx, store.GetBoardFieldParams{BoardID: b.ID, ID: p.FieldID}); err != nil {
			return ErrField
		}
	}
	err := s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		if _, err := q.LockBoardRow(ctx, b.ID); err != nil {
			return err
		}
		if p.SetValue {
			if err := s.setValue(ctx, q, b.ID, p.ItemID, f, p.Value, by); err != nil {
				return err
			}
		}
		return reposition(ctx, q, b.ID, p.ItemID, p.Before, p.After)
	})
	if err == nil {
		s.touch(ctx, b)
	}
	return err
}

// Reorder coloca un ítem justo antes o justo después de otro en el orden manual, sin tocar sus valores.
func (s *Service) Reorder(ctx context.Context, b Board, itemID, before, after uuid.UUID) error {
	return s.Place(ctx, b, Placement{ItemID: itemID, Before: before, After: after}, "")
}

// reposition pone el ítem junto a su ancla. Si ninguna ancla existe, no hace nada.
func reposition(ctx context.Context, q *store.Queries, boardID, id, before, after uuid.UUID) error {
	for _, c := range []struct {
		anchor   uuid.UUID
		isBefore bool
	}{{before, true}, {after, false}} {
		if c.anchor == uuid.Nil {
			continue
		}
		_, err := q.GetBoardItem(ctx, store.GetBoardItemParams{BoardID: boardID, ID: c.anchor})
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		return placeNextTo(ctx, q, boardID, id, c.anchor, c.isBefore)
	}
	return nil
}

// placeNextTo calcula la posición entre el ancla y su vecino (sin contar el ítem movido). Si los dos están casi pegados renumera
// el tablero y lo intenta otra vez.
func placeNextTo(ctx context.Context, q *store.Queries, boardID, id, anchor uuid.UUID, isBefore bool) error {
	for try := 0; try < 2; try++ {
		a, err := q.GetBoardItem(ctx, store.GetBoardItemParams{BoardID: boardID, ID: anchor})
		if err != nil {
			return err
		}
		var lo, hi float64
		if isBefore {
			hi = a.Position
			if lo, err = q.BoardPositionBefore(ctx, store.BoardPositionBeforeParams{Pos: hi, BoardID: boardID, Skip: id}); err != nil {
				return err
			}
		} else {
			lo = a.Position
			if hi, err = q.BoardPositionAfter(ctx, store.BoardPositionAfterParams{Pos: lo, BoardID: boardID, Skip: id}); err != nil {
				return err
			}
		}
		if hi-lo >= minGap {
			return q.SetBoardItemPosition(ctx, store.SetBoardItemPositionParams{BoardID: boardID, ID: id, Position: lo + (hi-lo)/2})
		}
		if err := q.RebalanceBoardPositions(ctx, boardID); err != nil {
			return err
		}
	}
	return ErrAnchor
}
