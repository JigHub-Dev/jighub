package issueimport

// Las tandas. Lo que aún no está aquí se junta y entra de una vez (issues.ImportNewBatch); lo que ya estaba, las filas de un
// CSV y los issues de una tanda que no entró van uno a uno. Cortada a medias, lo que no llegó a guardarse se trae la próxima.

import (
	"context"
	"errors"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/issues"
)

const (
	// tandaSize es como mucho cuántos issues entran a la vez. Al acabar cada página del origen entra lo que haya (pageEnd).
	tandaSize = 50
	// tandaBytes acota el texto que espera en memoria.
	tandaBytes = 2 << 20
)

// prepared es un issue de origen con todo lo suyo ya pedido, listo para guardar.
type prepared struct {
	i       Issue
	in      issues.ImportInput
	links   issueLinks
	cuts    Cuts
	escaped bool // trae `#N` neutralizados o direcciones de issues del origen
	over    bool // alguna lista pasaba de maxNested
	pending bool // una importación anterior no llegó a completarlo
}

func (pr *prepared) size() int {
	n := len(pr.in.Title) + len(pr.in.Body)
	for _, c := range pr.in.Comments {
		n += len(c.Body)
	}
	return n
}

// TextChange es un texto importado que pasa de Old a Body, si nadie lo cambió.
type TextChange struct {
	ID        uuid.UUID
	Old, Body string
}

// BulkTexts lo cumple el PictureStore que además lee y guarda varios textos de una vez.
type BulkTexts interface {
	// ImportedTextsOf es ImportedTexts de varios issues, por número.
	ImportedTextsOf(ctx context.Context, p conv.Project, numbers []int) (map[int][]ImportedText, error)
	// SetImportedTexts guarda los cambios; los textos que ya no están como en Old se quedan como están.
	SetImportedTexts(ctx context.Context, changes []TextChange) error
}

// textsOf lee los textos de esos issues de una vez, si el almacén sabe; los que no vengan se leen uno a uno.
func (m *Manager) textsOf(ctx context.Context, p conv.Project, numbers []int) map[int][]ImportedText {
	b, ok := m.Pictures.(BulkTexts)
	if !ok || len(numbers) == 0 {
		return nil
	}
	got, err := b.ImportedTextsOf(ctx, p, numbers)
	if err != nil {
		return nil
	}
	if got == nil {
		got = map[int][]ImportedText{}
	}
	for _, n := range numbers {
		if _, ok := got[n]; !ok {
			got[n] = nil
		}
	}
	return got
}

// batch es la tanda que espera.
type batch struct {
	items    []*prepared
	bytes    int
	comments int
	numbers  map[int]bool      // los números de origen que lleva
	logins   map[string]string // cada asignado se mira una vez por tanda: su handle aquí, o vacío
}

// matcher es issues.Service.MatchAssignees.
type matcher func(ctx context.Context, p conv.Project, logins []string) (matched, unmatched []string, err error)

// match es MatchAssignees recordando lo ya mirado en esta tanda.
func (b *batch) match(svc *issues.Service) matcher {
	return func(ctx context.Context, p conv.Project, logins []string) (matched, unmatched []string, err error) {
		for _, l := range logins {
			handle, seen := b.logins[l]
			if !seen {
				got, _, err := svc.MatchAssignees(ctx, p, []string{l})
				if err != nil {
					return nil, nil, err
				}
				if len(got) > 0 {
					handle = got[0]
				}
				if b.logins == nil {
					b.logins = map[string]string{}
				}
				b.logins[l] = handle
			}
			if handle != "" {
				matched = append(matched, handle)
			} else {
				unmatched = append(unmatched, l)
			}
		}
		return matched, unmatched, nil
	}
}

func (b *batch) add(pr *prepared) {
	if b.numbers == nil {
		b.numbers = map[int]bool{}
	}
	b.items = append(b.items, pr)
	b.numbers[pr.in.SourceNumber] = true
	b.bytes += pr.size()
	b.comments += len(pr.in.Comments)
}

func (b *batch) full() bool { return len(b.items) >= tandaSize || b.bytes >= tandaBytes }

// flush guarda la tanda. outcome anota cómo quedó cada issue y devuelve un error solo si hay que parar; still vuelve a mirar
// el permiso de quien importa antes de escribir.
func (m *Manager) flush(ctx context.Context, x *run, prov Provider, p conv.Project, b *batch, still func(bool) error,
	outcome func(pr *prepared, res issues.ImportResult, err error) error) error {
	items := b.items
	*b = batch{}
	if len(items) == 0 {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if authz.DiskFull() {
		return authz.ErrDiskFull
	}
	if err := still(false); err != nil {
		return err
	}
	in := make([]issues.ImportInput, len(items))
	for k, pr := range items {
		in[k] = pr.in
	}
	res, errs, err := m.svc.ImportNewBatch(ctx, p, in)
	if err != nil { // la tanda no entró: de uno en uno se sabe cuál es
		if ctx.Err() != nil {
			return ctx.Err()
		}
		for k, pr := range items {
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := still(k%recheckEvery == 0); err != nil {
				return err
			}
			one, err := m.svc.Import(ctx, p, pr.in)
			if err == nil {
				m.saved(ctx, x, prov, p, pr, one, nil)
			}
			if err := outcome(pr, one, err); err != nil {
				return err
			}
		}
		return nil
	}
	var texts map[int][]ImportedText
	if _, ok := prov.(uploader); ok && x.snap().ByID != uuid.Nil {
		var made []int
		for k := range items {
			if errs[k] == nil {
				made = append(made, res[k].Number)
			}
		}
		texts = m.textsOf(ctx, p, made)
		if w, ok := prov.(interface {
			warmPictures(context.Context, map[int][]ImportedText, []int)
		}); ok && m.Pictures != nil {
			w.warmPictures(ctx, texts, made)
		}
	}
	for k, pr := range items {
		if errs[k] == nil {
			m.saved(ctx, x, prov, p, pr, res[k], texts)
		}
		if err := outcome(pr, res[k], errs[k]); err != nil {
			return err
		}
	}
	return nil
}

// stops dice si el fallo de un issue para la importación entera.
func stops(ctx context.Context, err error) bool {
	var rl *RateLimitError
	return errors.As(err, &rl) || errors.Is(err, ErrAuth) || errors.Is(err, ErrBudget) || ctx.Err() != nil
}
