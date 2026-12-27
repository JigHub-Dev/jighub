package wiki

import (
	"context"
	"errors"
	"math"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/store"
)

// Item es una página en el índice.
type Item struct {
	Number      int32
	Slug, Title string
	UpdatedAt   time.Time
	By, ByKind  string
	ByID        *uuid.UUID
	Hidden      bool
	Pinned      bool // fijada al principio del índice
}

// List son las páginas de la wiki, las fijadas primero y las demás por título (como mucho MaxPages); las ocultas, solo para quien modera.
func (s *Service) List(ctx context.Context, p store.Project, who Who) ([]Item, error) {
	if err := s.canRead(ctx, p, who); err != nil {
		return nil, err
	}
	rows, err := s.q.ListWikiPages(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	var mod *bool // se pregunta solo si hay alguna oculta
	out := make([]Item, 0, len(rows))
	for _, r := range rows {
		if r.Hidden && mod == nil {
			m := s.moderator(ctx, p, who)
			mod = &m
		}
		if r.Hidden && !*mod {
			continue
		}
		out = append(out, Item{Number: r.Number, Slug: r.Slug, Title: r.Title, UpdatedAt: r.UpdatedAt.Time, By: r.AuthorName,
			ByKind: r.AuthorKind, ByID: r.AuthorID, Hidden: r.Hidden, Pinned: r.PinnedAt.Valid})
	}
	return out, nil
}

// Slugs son las direcciones que llevan a una página, ordenadas: con ellas md sabe qué enlaces faltan.
func (s *Service) Slugs(ctx context.Context, p store.Project, who Who) ([]string, error) {
	if err := s.canRead(ctx, p, who); err != nil {
		return nil, err
	}
	v, err := s.q.ListWikiSlugs(ctx, store.ListWikiSlugsParams{ProjectID: p.ID, WithHidden: s.moderator(ctx, p, who)})
	if err != nil {
		return nil, err
	}
	return sorted(v), nil
}

// Page es la versión vigente de una página.
type Page struct {
	ID          uuid.UUID // de qué página se trata, aunque cambie de dirección (Seen)
	Number      int32
	Slug, Title string
	Body        string
	Rev         int32 // la base de quien la edita
	CommentID   uuid.UUID
	UpdatedAt   time.Time
	By, ByKind  string
	ByID        *uuid.UUID
	Note        string
	Hidden      bool
}

// Get lee la página de la dirección slug. Si la dirección es vieja devuelve en moved la actual y ninguna página.
func (s *Service) Get(ctx context.Context, p store.Project, who Who, slug string) (out Page, moved string, err error) {
	if err := s.canRead(ctx, p, who); err != nil {
		return out, "", err
	}
	page, c, hidden, err := s.open(ctx, p, who, slug)
	if errors.Is(err, ErrNotFound) {
		to, aerr := s.q.GetWikiAlias(ctx, store.GetWikiAliasParams{ProjectID: p.ID, Slug: slug})
		if aerr == nil {
			// La dirección nueva de una página oculta no se le dice a quien no la modera: saldría de su título.
			if _, _, _, err := s.open(ctx, p, who, to); err != nil {
				return out, "", err
			}
			return out, to, nil
		}
		if !errors.Is(aerr, pgx.ErrNoRows) {
			return out, "", aerr
		}
	}
	if err != nil {
		return out, "", err
	}
	rev, err := s.q.GetWikiRevision(ctx, store.GetWikiRevisionParams{PageID: page.ID, Rev: page.Rev})
	if err != nil {
		return out, "", err
	}
	return Page{ID: page.ID, Number: page.Number, Slug: page.Slug, Title: page.Title, Body: c.Body, Rev: page.Rev, CommentID: c.ID,
		UpdatedAt: page.UpdatedAt.Time, By: rev.AuthorName, ByKind: rev.AuthorKind, ByID: rev.AuthorID, Note: rev.Note, Hidden: hidden}, "", nil
}

// SlugOf es la dirección de la página número n (los avisos de moderación y el historial enlazan por número).
func (s *Service) SlugOf(ctx context.Context, p store.Project, who Who, n int32) (string, error) {
	if err := s.canRead(ctx, p, who); err != nil {
		return "", err
	}
	page, err := s.q.GetWikiPageByNumber(ctx, store.GetWikiPageByNumberParams{ProjectID: p.ID, Number: n})
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", err
	}
	// Los números son correlativos: sin esto, probarlos diría la dirección (el título) de cada página oculta.
	if _, _, _, err := s.open(ctx, p, who, page.Slug); err != nil {
		return "", err
	}
	return page.Slug, nil
}

// SlugOfID es la dirección actual de la página con ese id: con ella, quien escribió desde una dirección que ya es de otra
// encuentra la suya. Una borrada, una de otro proyecto o una oculta para quien pide no existen.
func (s *Service) SlugOfID(ctx context.Context, p store.Project, who Who, id uuid.UUID) (string, error) {
	if err := s.canRead(ctx, p, who); err != nil {
		return "", err
	}
	page, err := s.q.GetWikiPageByID(ctx, store.GetWikiPageByIDParams{ProjectID: p.ID, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", err
	}
	if _, _, _, err := s.open(ctx, p, who, page.Slug); err != nil {
		return "", err
	}
	return page.Slug, nil
}

// Version es una entrada de la historia. Kept dice si su texto se conserva; Body solo lo llena Version.
type Version struct {
	Rev           int32
	Title, Note   string
	By, ByKind    string
	ByID          *uuid.UUID
	At            time.Time
	Current, Kept bool
	Body          string
	// Prev es la versión anterior, si conserva su texto; 0 si no la hay o ya no se conserva. Solo lo llena History.
	Prev int32
}

// History son las versiones de la página, de la más nueva a la más vieja, anteriores a before (0: desde la vigente). next es
// el before de la tanda siguiente, 0 si no hay más.
func (s *Service) History(ctx context.Context, p store.Project, who Who, slug string, before int32) (page Page, out []Version, next int32, err error) {
	page, moved, err := s.Get(ctx, p, who, slug)
	if err == nil && moved != "" { // un enlace a la historia con el nombre de antes sigue llevando a ella
		page, _, err = s.Get(ctx, p, who, moved)
	}
	if err != nil {
		return page, nil, 0, err
	}
	row, err := s.q.GetWikiPage(ctx, store.GetWikiPageParams{ProjectID: p.ID, Slug: page.Slug})
	if errors.Is(err, pgx.ErrNoRows) {
		return page, nil, 0, ErrNotFound
	}
	if err != nil {
		return page, nil, 0, err
	}
	if before <= 0 {
		before = math.MaxInt32
	}
	rows, err := s.q.ListWikiRevisions(ctx, store.ListWikiRevisionsParams{PageID: row.ID, Before: before, MaxFilas: PageSize + 1})
	if err != nil {
		return page, nil, 0, err
	}
	// Se pidió una de más: es la anterior de la última que se enseña.
	for i, r := range rows[:min(len(rows), PageSize)] {
		current := r.Rev == row.Rev
		v := Version{Rev: r.Rev, Title: r.Title, Note: r.Note, By: r.AuthorName, ByKind: r.AuthorKind, ByID: r.AuthorID,
			At: r.CreatedAt.Time, Current: current, Kept: current || r.Kept}
		if i+1 < len(rows) && rows[i+1].Kept {
			v.Prev = rows[i+1].Rev
		}
		out = append(out, v)
	}
	if len(rows) > PageSize {
		next = out[len(out)-1].Rev
	}
	return page, out, next, nil
}

// Version lee una versión de la página con su texto, si se conserva.
func (s *Service) Version(ctx context.Context, p store.Project, who Who, slug string, rev int32) (Page, Version, error) {
	var v Version
	if err := s.canRead(ctx, p, who); err != nil {
		return Page{}, v, err
	}
	row, c, hidden, err := s.open(ctx, p, who, slug)
	if errors.Is(err, ErrNotFound) { // como History: la dirección de antes vale
		if to, aerr := s.q.GetWikiAlias(ctx, store.GetWikiAliasParams{ProjectID: p.ID, Slug: slug}); aerr == nil {
			row, c, hidden, err = s.open(ctx, p, who, to)
		}
	}
	if err != nil {
		return Page{}, v, err
	}
	page := Page{ID: row.ID, Number: row.Number, Slug: row.Slug, Title: row.Title, Body: c.Body, Rev: row.Rev, CommentID: c.ID, UpdatedAt: row.UpdatedAt.Time, Hidden: hidden}
	r, err := s.q.GetWikiRevision(ctx, store.GetWikiRevisionParams{PageID: row.ID, Rev: rev})
	if errors.Is(err, pgx.ErrNoRows) {
		return page, v, ErrNotFound
	}
	if err != nil {
		return page, v, err
	}
	v = Version{Rev: r.Rev, Title: r.Title, Note: r.Note, By: r.AuthorName, ByKind: r.AuthorKind, ByID: r.AuthorID, At: r.CreatedAt.Time, Current: rev == row.Rev}
	if v.Current {
		v.Kept, v.Body = true, c.Body
		return page, v, nil
	}
	text, err := s.q.GetWikiRevisionText(ctx, store.GetWikiRevisionTextParams{CommentID: c.ID, Rev: rev})
	if errors.Is(err, pgx.ErrNoRows) || err == nil && text.PurgedAt.Valid {
		return page, v, nil
	}
	if err != nil {
		return page, v, err
	}
	v.Kept, v.Body = true, text.Body
	return page, v, nil
}

// Hit es una página que contiene lo buscado.
type Hit struct {
	Slug, Title, Snippet string
	UpdatedAt            time.Time
	InTitle              bool
}

// Search busca en títulos y textos como dice Terms (como mucho 50). Con menos de dos caracteres no busca.
func (s *Service) Search(ctx context.Context, p store.Project, who Who, query string) ([]Hit, error) {
	if err := s.canRead(ctx, p, who); err != nil {
		return nil, err
	}
	query = strings.TrimSpace(query)
	if n := utf8.RuneCountInString(query); !utf8.ValidString(query) || strings.ContainsRune(query, 0) || n < minSearch || n > maxSearch {
		return nil, nil
	}
	patterns, first := Terms(query)
	if len(patterns) == 0 {
		return nil, nil
	}
	rows, err := s.q.SearchWikiPages(ctx, store.SearchWikiPagesParams{ProjectID: p.ID, Patterns: patterns, First: first, WithHidden: s.moderator(ctx, p, who)})
	if err != nil {
		return nil, err
	}
	out := make([]Hit, 0, len(rows))
	for _, r := range rows {
		out = append(out, Hit{Slug: r.Slug, Title: r.Title, Snippet: strings.Join(strings.Fields(r.Snippet), " "), UpdatedAt: r.UpdatedAt.Time, InTitle: r.InTitle})
	}
	return out, nil
}
