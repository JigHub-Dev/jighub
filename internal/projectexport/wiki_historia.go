package projectexport

// La historia de la wiki: por cada página que va, sus versiones de la más nueva a la más vieja, en
// wiki/historial/<dirección>.jsonl. Es lo que quien exporta ya ve en «Historia»: una versión eliminada para siempre va sin
// texto, motivo ni título, y de las páginas borradas u ocultas no va nada.

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"jighub/internal/wiki"
)

type wikiVersionDoc struct {
	Rev        int32     `json:"version"`
	Title      string    `json:"titulo,omitempty"`
	Note       string    `json:"motivo,omitempty"`
	Author     string    `json:"autor"`
	AuthorKind string    `json:"clase_de_autor"`
	At         time.Time `json:"fecha"`
	Current    bool      `json:"vigente,omitempty"`
	Kept       bool      `json:"con_texto"`
	Body       string    `json:"texto,omitempty"`
}

// wikiHistory lleva la cuenta de los topes entre todas las páginas.
type wikiHistory struct {
	versions int
	bytes    int64
	cut      int // páginas cuya historia no va entera
}

// wikiVersions escribe la historia de una página. Una página que cambia o desaparece mientras se lee se queda con lo escrito.
func (w *writing) wikiVersions(ctx context.Context, who wiki.Who, page wiki.Page, h *wikiHistory) error {
	var enc *json.Encoder
	var before int32
	for {
		_, list, next, err := w.s.Wiki.History(ctx, w.p, who, page.Slug, before)
		if errors.Is(err, wiki.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		for _, v := range list {
			if h.versions >= w.max.WikiVersions {
				h.cut++
				return nil
			}
			doc := wikiVersionDoc{Rev: v.Rev, Title: v.Title, Note: v.Note, Author: v.By, AuthorKind: v.ByKind, At: v.At.UTC(), Current: v.Current}
			if v.Kept {
				_, full, err := w.s.Wiki.Version(ctx, w.p, who, page.Slug, v.Rev)
				if errors.Is(err, wiki.ErrNotFound) {
					return nil
				}
				if err != nil {
					return err
				}
				if full.Kept {
					if h.bytes+int64(len(full.Body)) > w.max.WikiHistoryBytes {
						h.cut++
						return nil
					}
					doc.Kept, doc.Body = true, full.Body
					h.bytes += int64(len(full.Body))
				}
			}
			if enc == nil {
				if enc, err = w.b.lines("wiki/historial/" + page.Slug + ".jsonl"); err != nil {
					return err
				}
			}
			if err := enc.Encode(doc); err != nil {
				return err
			}
			h.versions++
		}
		if next == 0 {
			return nil
		}
		before = next
	}
}
