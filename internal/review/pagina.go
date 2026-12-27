package review

// Lectura paginada de las revisiones de un cambio: se eligen sin leer sus textos y después se leen solo las elegidas.

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/conv"
	"jighub/internal/db"
	"jighub/internal/store"
)

const (
	pageHead = 5       // primeras revisiones que salen siempre
	pageSpan = 20      // las del tramo pedido
	pageTail = 20      // las últimas
	pageOpen = 20      // reparos abiertos más nuevos, estén donde estén
	listText = 2 << 20 // texto que lee como mucho una petición de la API, salvo que una sola revisión pese más
)

// PageRequest es la parte de las revisiones que pide quien mira la pestaña.
type PageRequest struct {
	After  int64      // puesto tras el que empieza el tramo del medio; 0: solo principio y final
	Review *uuid.UUID // revisión que tiene que salir (la de un enlace #rev-…)
}

// Gap marca revisiones sin cargar antes de Paged.Items[Before]: se leen pidiendo After.
type Gap struct {
	Before int
	After  int64
}

// Paged son las revisiones que pinta la pestaña, de la más vieja a la más nueva.
type Paged struct {
	Items []Item
	Gaps  []Gap
	Any   bool // el cambio tiene alguna revisión: sin ninguna no hay resumen, revisores ni copias que leer
}

// LoadPage lee el principio, el final, el tramo que pida req, su revisión y los reparos abiertos más nuevos. siHay son lecturas
// que solo hacen falta si el cambio tiene alguna revisión: van a la vez que los textos.
func (s *Service) LoadPage(ctx context.Context, p conv.Project, tx uint64, req PageRequest, siHay ...func(context.Context) error) (Paged, error) {
	skip, span := min(max(req.After, 0), 1<<40), int64(0) // acotado: sumado al tramo no desborda
	if skip > 0 {
		span = pageSpan
	}
	var focus uuid.UUID
	if req.Review != nil {
		focus = *req.Review
	}
	rows, err := s.q.PageReviewIDs(ctx, store.PageReviewIDsParams{ProjectID: p.ID, Tx: int64(tx), Head: pageHead, Tail: pageTail,
		Skip: skip, Span: span, Focus: focus, Opens: pageOpen})
	if err != nil {
		return Paged{}, err
	}
	ids := make([]uuid.UUID, 0, len(rows))
	for _, r := range rows {
		ids = append(ids, r.ID)
	}
	var items []Item
	reads := []func(context.Context) error{func(ctx context.Context) (err error) { items, err = s.Read(ctx, p, tx, ids); return err }}
	if len(rows) > 0 {
		reads = append(reads, siHay...)
	}
	if err := db.Juntas(ctx, reads...); err != nil {
		return Paged{}, err
	}
	out := Paged{Items: items, Any: len(rows) > 0}
	var prev int64
	for i, r := range rows {
		if r.Pos > prev+1 && i <= len(items) {
			out.Gaps = append(out.Gaps, Gap{Before: i, After: prev})
		}
		prev = r.Pos
	}
	return out, nil
}

// Plan es la página de la API, ya elegida y sin leer: Bytes y len(IDs) dicen cuánto apartar antes.
type Plan struct {
	IDs   []uuid.UUID
	Bytes int64
	Next  string // para pedir lo que sigue; «» si no hay más
}

// PlanList elige las revisiones que siguen a after: hasta limit, y menos si pesan más de listText.
func (s *Service) PlanList(ctx context.Context, p conv.Project, tx uint64, after *uuid.UUID, limit int) (Plan, error) {
	if after != nil {
		r, err := s.q.GetReview(ctx, *after)
		if errors.Is(err, pgx.ErrNoRows) || err == nil && (r.ProjectID != p.ID || r.Tx != int64(tx)) {
			return Plan{}, conv.ErrBadCursor
		}
		if err != nil {
			return Plan{}, err
		}
	}
	rows, err := s.q.ReviewsAfter(ctx, store.ReviewsAfterParams{After: after, ProjectID: p.ID, Tx: int64(tx), N: int32(limit) + 1})
	if err != nil {
		return Plan{}, err
	}
	var out Plan
	for i, r := range rows {
		if i == limit || i > 0 && out.Bytes+r.Bytes > listText {
			out.Next = out.IDs[len(out.IDs)-1].String()
			break
		}
		out.IDs, out.Bytes = append(out.IDs, r.ID), out.Bytes+r.Bytes
	}
	return out, nil
}

// Read lee esas revisiones de @tx, de la más vieja a la más nueva.
func (s *Service) Read(ctx context.Context, p conv.Project, tx uint64, ids []uuid.UUID) ([]Item, error) {
	if len(ids) == 0 {
		return []Item{}, nil
	}
	rows, err := s.q.ListReviewsByID(ctx, store.ListReviewsByIDParams{ProjectID: p.ID, Tx: int64(tx), Ids: ids})
	if err != nil {
		return nil, err
	}
	return s.items(ctx, p, rows), nil
}

// Reviewers son los nombres, en minúsculas, de quienes revisaron @tx.
func (s *Service) Reviewers(ctx context.Context, p conv.Project, tx uint64) ([]string, error) {
	return s.q.ReviewerNames(ctx, store.ReviewerNamesParams{ProjectID: p.ID, Tx: int64(tx)})
}

// Copies son, sin sus textos, las revisiones de @tx que se copiaron a alguna de esas notas de jig o que ids nombra: con ellas
// se sabe qué notas ya se enseñan como revisión.
func (s *Service) Copies(ctx context.Context, p conv.Project, tx uint64, notes []string, ids []uuid.UUID) ([]Item, error) {
	if len(notes) == 0 && len(ids) == 0 {
		return nil, nil
	}
	rows, err := s.q.ReviewCopies(ctx, store.ReviewCopiesParams{ProjectID: p.ID, Tx: int64(tx), Notes: notes, Ids: ids})
	if err != nil {
		return nil, err
	}
	out := make([]Item, 0, len(rows))
	for _, r := range rows {
		it := Item{ID: r.ID, State: r.State, Reviewer: r.ReviewerName, Open: r.State == "concern" && !r.ResolvedAt.Valid}
		if r.JigNoteID != nil {
			it.JigNoteID = *r.JigNoteID
		}
		out = append(out, it)
	}
	return out, nil
}
