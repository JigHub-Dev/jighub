package wiki

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/conv"
	"jighub/internal/gallery"
	"jighub/internal/md"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/tope"
)

// ImportResult es lo que pasó al traer páginas de otro sistema.
type ImportResult struct {
	Created, Existing int
	Skipped           []ImportSkipped
}

// ImportSkipped es una página que no entró, y por qué.
type ImportSkipped struct{ Title, Why string }

var errHave = errors.New("la página ya existe") // idioma: no (interno, no se enseña)

// ErrImportBusy es pedir traer un archivo cuando ya hay otros entrando.
var ErrImportBusy = newError(http.StatusServiceUnavailable, textos.EntregaCWikiOtrasImportaciones)

// zipImports acota los archivos que se traen a la vez: cada uno se tiene entero en memoria.
var zipImports = tope.New(2, 1, 2*time.Second)

// StartImport comprueba que who puede editar, cuenta una escritura y toma hueco para traer un archivo. Llama a release al
// terminar.
func (s *Service) StartImport(ctx context.Context, p store.Project, who Who) (release func(), err error) {
	if err := s.canEdit(ctx, p, who); err != nil {
		return nil, err
	}
	release, ok := zipImports.Acquire(ctx)
	if !ok {
		return nil, ErrImportBusy
	}
	if err := s.conv.Charge(ctx, who.conv(), p.ID, 0); err != nil {
		release()
		return nil, err
	}
	return release, nil
}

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
		if in.Source != "" {
			// Traída antes y renombrada aquí: su dirección vieja redirige y no se trae otra vez.
			if _, slug, bad := clean(ctx, in); bad == nil {
				renamed, err := s.q.WikiImportRenamed(ctx, store.WikiImportRenamedParams{Source: in.Source, ProjectID: p.ID, Slug: slug})
				if err != nil {
					return res, err
				}
				if renamed {
					res.Existing++
					continue
				}
			}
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
		// Las versiones anteriores que sigan siendo válidas, neutralizadas como la vigente.
		versions := make([]Draft, 0, len(in.Older)+1)
		for _, old := range in.Older {
			text, oerr := md.Neutralize(ctx, old.Body)
			if oerr != nil {
				continue
			}
			title := old.Title
			if title == "" {
				title = d.Title
			}
			if past, _, oerr := clean(ctx, Draft{Title: title, Body: text, Note: old.Note}); oerr == nil {
				past.Author = old.Author
				versions = append(versions, past)
			}
		}
		last := d
		last.Author = in.Author
		versions = append(versions, last)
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
			var by *uuid.UUID
			if who.User.ID != uuid.Nil {
				by = &who.User.ID
			}
			solo := by
			if in.Author != "" || len(versions) > 1 {
				solo = nil // lo escribieron otras personas
			}
			var page store.WikiPage
			var saved store.ConvComment
			for k, v := range versions {
				if saved, err = s.conv.PutDoc(ctx, q, sub(p, n), actor, v.Body); err != nil {
					return err
				}
				if err := s.conv.StoredIn(ctx, q, p.ID, len(v.Body)); err != nil {
					return err
				}
				if k == 0 {
					if page, err = q.InsertWikiPage(ctx, store.InsertWikiPageParams{ProjectID: p.ID, Number: n, Slug: slug, Title: d.Title,
						CommentID: saved.ID, Rev: saved.Rev, SoloAuthorID: solo}); err != nil {
						return err
					}
				} else if err := q.UpdateWikiPage(ctx, store.UpdateWikiPageParams{ID: page.ID, Slug: slug, Title: d.Title, Rev: saved.Rev, SoloAuthorID: solo}); err != nil {
					return err
				}
				rev := store.InsertWikiRevisionParams{PageID: page.ID, ProjectID: p.ID, Rev: saved.Rev, Title: v.Title,
					Slug: slug, Note: v.Note, AuthorID: by, AuthorKind: actor.Kind, AuthorName: actor.Name}
				if v.Author != "" {
					rev.AuthorID, rev.AuthorKind, rev.AuthorName = nil, "system", v.Author
				}
				if err := q.InsertWikiRevision(ctx, rev); err != nil {
					return err
				}
			}
			if in.Source == "" {
				return nil
			}
			return q.MarkWikiRevisionImported(ctx, store.MarkWikiRevisionImportedParams{Source: in.Source, PageID: page.ID, Rev: saved.Rev})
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

// Complete pasa por fix el texto de las páginas que siguen tal como se trajeron de source y guarda, sin versión nueva, lo
// que cambie: lo que un corte o una espera del origen dejó sin poner. Una página que alguien editó o renombró aquí no se
// toca. Devuelve cuántas cambiaron.
func (s *Service) Complete(ctx context.Context, p store.Project, who Who, source string, fix func(ctx context.Context, title, body string) (string, error)) (int, error) {
	if source == "" {
		return 0, nil
	}
	rows, err := s.q.ListImportedWikiPages(ctx, store.ListImportedWikiPagesParams{ProjectID: p.ID, Source: source})
	if err != nil {
		return 0, err
	}
	n := 0
	for _, r := range rows {
		if err := ctx.Err(); err != nil {
			return n, err
		}
		if err := s.canEdit(ctx, p, who); err != nil {
			return n, err
		}
		body, err := fix(ctx, r.Title, r.Body)
		if err != nil {
			return n, err
		}
		if body == r.Body || len(body) > MaxBody || strings.TrimSpace(body) == "" {
			continue
		}
		// Lo ya copiado se enlaza aunque se haya cancelado.
		changed, err := s.q.SetImportedWikiText(context.WithoutCancel(ctx), store.SetImportedWikiTextParams{Body: body, ID: r.CommentID, OldBody: r.Body})
		if err != nil {
			return n, err
		}
		n += int(changed)
	}
	return n, nil
}

// Adapt cambia el texto de la página i antes de guardarla: quien importa pone ahí sus imágenes y sus enlaces. Se llama solo
// para la que va a entrar.
type Adapt func(ctx context.Context, i int, body string) (string, error)

// ImportImage es AddImage para una importación: no cuenta para el ritmo, y si la wiki ya tiene esa misma imagen (mismo
// nombre y mismos bytes, de un intento anterior) devuelve la que hay. added dice si es nueva.
func (s *Service) ImportImage(ctx context.Context, p store.Project, who Who, name string, pic gallery.Picture) (id uuid.UUID, added bool, err error) {
	return s.importBlob(ctx, p, who, name, pic.MIME, pic.Data, nil)
}

// ImportFile es ImportImage para un archivo que no es imagen: se guarda tal cual y solo se entrega como descarga.
func (s *Service) ImportFile(ctx context.Context, p store.Project, who Who, name string, data []byte) (id uuid.UUID, added bool, err error) {
	if name = conv.FileName(name); name == "" {
		name = "archivo"
	}
	return s.importBlob(ctx, p, who, name, FileMIME, data, &name)
}

func (s *Service) importBlob(ctx context.Context, p store.Project, who Who, name, kind string, data []byte, file *string) (id uuid.UUID, added bool, err error) {
	if err := s.canEdit(ctx, p, who); err != nil {
		return id, false, err
	}
	rows, err := s.q.ListWikiImages(ctx, p.ID)
	if err != nil {
		return id, false, err
	}
	for _, r := range rows {
		if r.Name != imageName(name) || r.Mime != kind || r.Bytes != int64(len(data)) {
			continue
		}
		have, err := s.q.GetWikiImage(ctx, store.GetWikiImageParams{ProjectID: p.ID, ID: r.ID})
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return id, false, err
		}
		if err == nil && bytes.Equal(have.Data, data) {
			return r.ID, false, nil
		}
	}
	id, err = s.add(conv.Charged(ctx), p, who, name, kind, data, file)
	return id, err == nil, err
}
