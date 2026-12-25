package boards

import (
	"context"
	"errors"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/store"
)

// Copiar un tablero: el «make a copy» de GitHub Projects, que sirve también para usar uno como plantilla. La copia es de la
// misma organización, nace privada y abierta, y lleva campos, opciones, iteraciones, límites de columna, vistas y reglas. Los
// borradores y los issues van solo si se piden. Quien llama comprueba que puede leer el original y crear tableros.

// MaxCopyItems es cuántas tarjetas (borradores e issues) puede llevar una copia.
const MaxCopyItems = 500

// ErrCopyTooBig: hay más tarjetas que MaxCopyItems. No se copia a medias.
var ErrCopyTooBig = errors.New("son más de 500 tarjetas: copia el tablero sin ellas, o quita o archiva algunas antes")

// CopyOptions es lo que se elige al copiar.
type CopyOptions struct {
	Title  string // vacío: «Copia de …»
	Drafts bool
	Issues bool
	// Readable dice qué proyectos puede leer quien copia: los issues de los demás no van. Nil: no va ningún issue.
	Readable func(projectID uuid.UUID) bool
}

// Copy crea una copia de src y devuelve también cuántas tarjetas lleva.
func (s *Service) Copy(ctx context.Context, src Board, actor conv.Actor, o CopyOptions) (Board, int, error) {
	title := strings.TrimSpace(o.Title)
	if title == "" {
		title = "Copia de " + src.Title
		if r := []rune(title); len(r) > 80 {
			title = string(r[:80])
		}
	}
	in, err := cleanBoard(BoardInput{Title: title, Description: src.Description, Visibility: authz.VisPrivate})
	if err != nil {
		return Board{}, 0, err
	}
	// Las reglas pendientes se aplican en el original antes de copiar sus valores.
	if !src.Closed() {
		if err := s.Reconcile(ctx, src); err != nil {
			return Board{}, 0, err
		}
	}
	var out store.Board
	copied := 0
	err = s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		rows, err := q.ListBoardItems(ctx, store.ListBoardItemsParams{BoardID: src.ID})
		if err != nil {
			return err
		}
		items := rows[:0:0]
		size := len(in.Description)
		for _, r := range rows {
			switch {
			case r.ProjectID == nil && o.Drafts:
				size += len(r.DraftTitle) + len(r.DraftBody)
			case r.ProjectID != nil && o.Issues && o.Readable != nil && o.Readable(*r.ProjectID):
			default:
				continue
			}
			items = append(items, r)
		}
		if len(items) > MaxCopyItems {
			return ErrCopyTooBig
		}
		// Una copia cuenta como una escritura, con el texto que repite: es lo que frena copiar en bucle.
		if err := s.charge(ctx, q, actor, size); err != nil {
			return err
		}
		n, err := q.NextBoardNumber(ctx, src.OrgID)
		if err != nil {
			return err
		}
		out, err = q.InsertBoard(ctx, store.InsertBoardParams{
			OrgID: src.OrgID, Number: n, Title: in.Title, Description: in.Description, Visibility: in.Visibility, CreatedBy: actor.UserID, CreatedByName: actor.Name,
		})
		if err != nil {
			return err
		}
		if src.ArchiveAfterDays > 0 {
			if err := q.SetBoardArchiveAfter(ctx, store.SetBoardArchiveAfterParams{ID: out.ID, ArchiveAfterDays: int32(src.ArchiveAfterDays)}); err != nil {
				return err
			}
			out.ArchiveAfterDays = int32(src.ArchiveAfterDays)
		}
		// ids lleva cada campo, opción e iteración del original a su copia.
		ids, err := copyShape(ctx, q, src.ID, out.ID)
		if err != nil {
			return err
		}
		if len(items) == 0 {
			return nil
		}
		vals, err := q.ListBoardValues(ctx, store.ListBoardValuesParams{BoardID: src.ID})
		if err != nil {
			return err
		}
		values := map[uuid.UUID][]store.BoardValue{}
		for _, v := range vals {
			values[v.ItemID] = append(values[v.ItemID], v)
		}
		mapped := func(id *uuid.UUID) *uuid.UUID {
			if id == nil {
				return nil
			}
			v := ids[*id]
			return &v
		}
		for _, r := range items {
			var row store.BoardItem
			if r.ProjectID == nil {
				row, err = q.InsertBoardDraftItem(ctx, store.InsertBoardDraftItemParams{BoardID: out.ID, Title: r.DraftTitle, Body: r.DraftBody, Position: r.Position, AddedBy: actor.Name})
			} else {
				row, err = q.InsertBoardIssueItem(ctx, store.InsertBoardIssueItemParams{BoardID: out.ID, ProjectID: r.ProjectID, IssueNumber: r.IssueNumber, Position: r.Position, AddedBy: actor.Name})
			}
			if err != nil {
				return err
			}
			// Los valores son los del original: aquí no corre la regla «al añadir».
			for _, v := range values[r.ID] {
				if err := q.UpsertBoardValue(ctx, store.UpsertBoardValueParams{
					ItemID: row.ID, FieldID: ids[v.FieldID], TextValue: v.TextValue, NumberValue: v.NumberValue, DateValue: v.DateValue,
					OptionID: mapped(v.OptionID), IterationID: mapped(v.IterationID), UpdatedBy: actor.Name,
				}); err != nil {
					return err
				}
			}
			copied++
		}
		return nil
	})
	if err != nil {
		return Board{}, 0, err
	}
	return boardOf(out), copied, nil
}

// copyShape copia de un tablero a otro los campos (con opciones, iteraciones y límites), las vistas y las reglas.
func copyShape(ctx context.Context, q *store.Queries, from, to uuid.UUID) (map[uuid.UUID]uuid.UUID, error) {
	ids := map[uuid.UUID]uuid.UUID{}
	fields, err := q.ListBoardFields(ctx, from)
	if err != nil {
		return nil, err
	}
	for _, f := range fields {
		n, err := q.InsertBoardField(ctx, store.InsertBoardFieldParams{BoardID: to, Name: f.Name, Kind: f.Kind, IterDays: f.IterDays, IterStart: f.IterStart})
		if err != nil {
			return nil, err
		}
		ids[f.ID] = n.ID
	}
	options, err := q.ListBoardOptions(ctx, from)
	if err != nil {
		return nil, err
	}
	for _, o := range options {
		n, err := q.InsertBoardOption(ctx, store.InsertBoardOptionParams{FieldID: ids[o.FieldID], Name: o.Name, Color: o.Color, Description: o.Description})
		if err != nil {
			return nil, err
		}
		ids[o.ID] = n.ID
		if o.ClosesIssue {
			if err := q.SetBoardOptionCloses(ctx, store.SetBoardOptionClosesParams{ID: n.ID, ClosesIssue: true}); err != nil {
				return nil, err
			}
		}
		if o.ItemLimit != nil {
			if _, err := q.SetBoardOptionLimit(ctx, store.SetBoardOptionLimitParams{FieldID: n.FieldID, ID: n.ID, ItemLimit: o.ItemLimit}); err != nil {
				return nil, err
			}
		}
	}
	iterations, err := q.ListBoardIterations(ctx, from)
	if err != nil {
		return nil, err
	}
	for _, it := range iterations {
		n, err := q.InsertBoardIteration(ctx, store.InsertBoardIterationParams{FieldID: ids[it.FieldID], Title: it.Title, StartOn: it.StartOn, Days: it.Days})
		if err != nil {
			return nil, err
		}
		ids[it.ID] = n.ID
		if it.ItemLimit != nil {
			if _, err := q.SetBoardIterationLimit(ctx, store.SetBoardIterationLimitParams{FieldID: n.FieldID, ID: n.ID, ItemLimit: it.ItemLimit}); err != nil {
				return nil, err
			}
		}
	}
	// La configuración de una vista nombra campos por su id: se cambian por los de la copia.
	pairs := make([]string, 0, 2*len(ids))
	for old, n := range ids {
		pairs = append(pairs, old.String(), n.String())
	}
	swap := strings.NewReplacer(pairs...)
	views, err := q.ListBoardViews(ctx, from)
	if err != nil {
		return nil, err
	}
	for _, v := range views {
		if _, err := q.InsertBoardView(ctx, store.InsertBoardViewParams{BoardID: to, Name: v.Name, Layout: v.Layout, Config: []byte(swap.Replace(string(v.Config)))}); err != nil {
			return nil, err
		}
	}
	rules, err := q.ListBoardRules(ctx, from)
	if err != nil {
		return nil, err
	}
	for _, r := range rules {
		if err := q.UpsertBoardRule(ctx, store.UpsertBoardRuleParams{BoardID: to, Trigger: r.Trigger, FieldID: ids[r.FieldID], OptionID: ids[r.OptionID]}); err != nil {
			return nil, err
		}
	}
	return ids, nil
}
