package wiki

import (
	"bytes"
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/conv"
	"jighub/internal/gallery"
	"jighub/internal/md"
	"jighub/internal/store"
)

// ImportResult es lo que pasó al traer páginas de otro sistema.
type ImportResult struct {
	Created, Existing int
	Skipped           []ImportSkipped
}

// ImportSkipped es una página que no entró, y por qué.
type ImportSkipped struct{ Title, Why string }

var errHave = errors.New("la página ya existe")

// Import guarda a nombre de who las páginas de la wiki de un repositorio migrado. Una dirección que ya existe no se toca: en
// jighub alguien pudo editarla. Las referencias del texto (`#12`, `@ana`) son del origen y se neutralizan. No cuenta contra
// el ritmo de escritura de la persona: es texto importado, como el de los issues. Devuelve lo hecho también cuando falla.
func (s *Service) Import(ctx context.Context, p store.Project, who Who, pages []Draft, adapt Adapt) (ImportResult, error) {
	var res ImportResult
	ctx = conv.Charged(ctx)
	actor := who.conv()
	for i, in := range pages {
		if err := s.canEdit(ctx, p, who); err != nil {
			return res, err
		}
		if adapt != nil {
			// Solo la página que va a entrar trae sus imágenes: la que ya está, o no se admite, no deja nada guardado.
			_, slug, bad := clean(ctx, in)
			var rejected *Error
			if bad != nil && !errors.As(bad, &rejected) {
				return res, bad
			}
			if bad == nil {
				if _, err := s.q.GetWikiPage(ctx, store.GetWikiPageParams{ProjectID: p.ID, Slug: slug}); err == nil {
					res.Existing++
					continue
				} else if !errors.Is(err, pgx.ErrNoRows) {
					return res, err
				}
				have, err := s.q.CountWikiPages(ctx, p.ID)
				if err != nil {
					return res, err
				}
				if have < MaxPages {
					if in.Body, err = adapt(ctx, i, in.Body); err != nil {
						return res, err
					}
				}
			}
		}
		body, err := md.Neutralize(ctx, in.Body)
		var d Draft
		var slug string
		if err == nil {
			d, slug, err = clean(ctx, Draft{Title: in.Title, Body: body, Note: in.Note})
		}
		var we *Error
		switch {
		case errors.As(err, &we), errors.Is(err, md.ErrUnreadable):
			res.Skipped = append(res.Skipped, ImportSkipped{Title: in.Title, Why: err.Error()})
			continue
		case err != nil:
			return res, err
		}
		err = s.conv.DocTx(ctx, func(ctx context.Context, q *store.Queries) error {
			n, err := q.NextWikiNumber(ctx, p.ID) // bloquea la fila del proyecto: las altas van de una en una
			if err != nil {
				return err
			}
			if _, err := q.GetWikiPage(ctx, store.GetWikiPageParams{ProjectID: p.ID, Slug: slug}); err == nil {
				return errHave
			} else if !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
			have, err := q.CountWikiPages(ctx, p.ID)
			if err != nil {
				return err
			}
			if have >= MaxPages {
				return ErrTooMany
			}
			if err := q.DeleteWikiAlias(ctx, store.DeleteWikiAliasParams{ProjectID: p.ID, Slug: slug}); err != nil {
				return err
			}
			saved, err := s.conv.PutDoc(ctx, q, sub(p, n), actor, d.Body)
			if err != nil {
				return err
			}
			if err := s.conv.StoredIn(ctx, q, p.ID, len(d.Body)); err != nil {
				return err
			}
			var by *uuid.UUID
			if who.User.ID != uuid.Nil {
				by = &who.User.ID
			}
			page, err := q.InsertWikiPage(ctx, store.InsertWikiPageParams{ProjectID: p.ID, Number: n, Slug: slug, Title: d.Title,
				CommentID: saved.ID, Rev: saved.Rev, SoloAuthorID: by})
			if err != nil {
				return err
			}
			return q.InsertWikiRevision(ctx, store.InsertWikiRevisionParams{PageID: page.ID, ProjectID: p.ID, Rev: saved.Rev, Title: d.Title,
				Slug: slug, Note: d.Note, AuthorID: by, AuthorKind: actor.Kind, AuthorName: actor.Name})
		})
		switch {
		case errors.Is(err, errHave), unique(err):
			res.Existing++
		case err != nil:
			return res, err
		default:
			res.Created++
		}
	}
	return res, nil
}

// Adapt cambia el texto de la página i antes de guardarla: quien importa pone ahí sus imágenes y sus enlaces. Se llama solo
// para la que va a entrar.
type Adapt func(ctx context.Context, i int, body string) (string, error)

// ImportImage es AddImage para una importación: no cuenta para el ritmo, y si la wiki ya tiene esa misma imagen (mismo
// nombre y mismos bytes, de un intento anterior) devuelve la que hay. added dice si es nueva.
func (s *Service) ImportImage(ctx context.Context, p store.Project, who Who, name string, pic gallery.Picture) (id uuid.UUID, added bool, err error) {
	if err := s.canEdit(ctx, p, who); err != nil {
		return id, false, err
	}
	rows, err := s.q.ListWikiImages(ctx, p.ID)
	if err != nil {
		return id, false, err
	}
	for _, r := range rows {
		if r.Name != imageName(name) || r.Mime != pic.MIME || r.Bytes != int64(len(pic.Data)) {
			continue
		}
		have, err := s.q.GetWikiImage(ctx, store.GetWikiImageParams{ProjectID: p.ID, ID: r.ID})
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return id, false, err
		}
		if err == nil && bytes.Equal(have.Data, pic.Data) {
			return r.ID, false, nil
		}
	}
	id, err = s.AddImage(conv.Charged(ctx), p, who, name, pic)
	return id, err == nil, err
}
