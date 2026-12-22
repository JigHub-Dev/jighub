package jighub

import (
	"context"
	"iter"
	"net/url"
	"strconv"
)

// Page es una página de una lista por cursor: `{"data": [...], "next_cursor": "…"|null}`.
type Page[T any] struct {
	Data       []T     `json:"data"`
	NextCursor *string `json:"next_cursor"`
}

// HasNext dice si hay otra página después de esta.
func (p *Page[T]) HasNext() bool { return p != nil && p.NextCursor != nil && *p.NextCursor != "" }

// listAll recorre todas las páginas de una lista. `fetch` pide una página con el cursor dado (vacío: la primera). Termina cuando
// no hay cursor siguiente, o cuando llega una página vacía con el mismo cursor que se mandó: así acaba el listado de eventos,
// que siempre trae cursor (es desde donde seguir sondeando). Una página vacía con un cursor nuevo se sigue (los cambios con
// filtros pueden darla). El iterador entrega el error de una página y se detiene.
func listAll[T any](ctx context.Context, cursor string, fetch func(ctx context.Context, cursor string) (*Page[T], error)) iter.Seq2[T, error] {
	return func(yield func(T, error) bool) {
		var zero T
		for {
			if err := ctx.Err(); err != nil {
				yield(zero, err)
				return
			}
			p, err := fetch(ctx, cursor)
			if err != nil {
				yield(zero, err)
				return
			}
			for _, v := range p.Data {
				if !yield(v, nil) {
					return
				}
			}
			if !p.HasNext() || (len(p.Data) == 0 && *p.NextCursor == cursor) {
				return
			}
			cursor = *p.NextCursor
		}
	}
}

func setQuery(q url.Values, key, val string) {
	if val != "" {
		q.Set(key, val)
	}
}

func setQueryInt(q url.Values, key string, val int64) {
	if val != 0 {
		q.Set(key, strconv.FormatInt(val, 10))
	}
}

func setQueryBool(q url.Values, key string, val bool) {
	if val {
		q.Set(key, "true")
	}
}

func formatInt(v int64) string { return strconv.FormatInt(v, 10) }

func formatBool(v bool) string { return strconv.FormatBool(v) }
