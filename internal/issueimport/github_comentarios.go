package issueimport

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"
)

// GitHub da los comentarios de todo el repositorio en una lista (/issues/comments, 100 por página) además de issue por issue. La
// lista se lee a medida que hace falta, desde el primer issue que los pide, y lo leído de issues que aún no tocan espera en memoria
// sin pasar de CommentBytes. Solo se lee otra página si las anteriores ya ahorraron las peticiones que costaron, más feedSlack:
// donde casi nada se importa, o los comentarios quedan muy lejos, se pide hilo a hilo, y nunca se gasta mucho más cupo que así.
const feedSlack = 2

// feedMargin es cuánto antes del issue se empieza a leer: `since` es «después de».
const feedMargin = time.Minute

type commentFeed struct {
	next   string    // la página siguiente; vacío sin empezar o ya acabada
	since  time.Time // desde cuándo se pidió la lista
	last   time.Time // creación del comentario más nuevo leído
	ended  bool      // no hay más páginas
	off    bool      // la lista no se pudo leer: hilo a hilo
	listed []int     // issues con comentarios que dio la lista de issues y aún no se atendieron, en su orden
	open   map[int]bool
	newest time.Time         // creación del último issue de la lista
	wait   map[int][]Comment // leídos, a la espera de su issue
	held   int               // lo que pesan
	read   int               // peticiones de la lista
	saved  int               // issues atendidos con ella
	chosen map[int]bool      // decidido de antemano (expect): salen de la lista, o hilo a hilo
}

func newCommentFeed() *commentFeed {
	return &commentFeed{open: map[int]bool{}, wait: map[int][]Comment{}, chosen: map[int]bool{}}
}

func weight(c Comment) int { return len(c.Body) + len(c.Author) + len(c.URL) + 200 }

// seen anota un issue de la lista.
func (f *commentFeed) seen(i Issue) {
	if i.CreatedAt.After(f.newest) {
		f.newest = i.CreatedAt
	}
	if i.Skipped || i.Comments == 0 {
		f.drop(i.Number)
		return
	}
	f.listed = append(f.listed, i.Number)
	f.open[i.Number] = true
}

func (f *commentFeed) drop(number int) {
	for _, c := range f.wait[number] {
		f.held -= weight(c)
	}
	delete(f.wait, number)
	delete(f.open, number)
	delete(f.chosen, number)
}

// pass olvida los de la lista anteriores a number, que ya no se van a pedir. Dice si number es de la lista.
func (f *commentFeed) pass(number int) bool {
	if !f.open[number] {
		return false
	}
	for len(f.listed) > 0 && f.listed[0] != number {
		f.drop(f.listed[0])
		f.listed = f.listed[1:]
	}
	return true
}

// add guarda un comentario leído si su issue puede pedirlo. Uno anterior al último issue de la lista y que no está pendiente es de
// un pull request, de un issue que no se importa o de uno ya atendido.
func (f *commentFeed) add(number int, c Comment) {
	if c.CreatedAt.After(f.last) {
		f.last = c.CreatedAt
	}
	if !f.open[number] && c.CreatedAt.Before(f.newest) {
		return
	}
	// Al volver a pedir desde una hora, o si la lista se mueve al paginar, alguno llega dos veces.
	if slices.ContainsFunc(f.wait[number], func(o Comment) bool { return o.ID == c.ID }) {
		return
	}
	f.wait[number] = append(f.wait[number], c)
	f.held += weight(c)
}

func (g *GitHub) restart(since time.Time) {
	f := g.feed
	f.since, f.ended = since, false
	if g.ahead != nil { // las páginas adelantadas de la lista anterior ya no valen
		g.ahead.forget(func(key string) bool { return strings.Contains(key, "/issues/comments?") })
	}
	q := url.Values{"sort": {"created"}, "direction": {"asc"}, "per_page": {"100"}, "since": {since.UTC().Format(time.RFC3339)}}
	f.next = g.path("/issues/comments", q)
}

// feedPage lee la página siguiente de la lista.
func (g *GitHub) feedPage(ctx context.Context) error {
	f := g.feed
	for number, cs := range f.wait {
		if !f.open[number] && cs[0].CreatedAt.Before(f.newest) {
			f.drop(number)
		}
	}
	u, err := url.Parse(f.next)
	if err != nil {
		return g.unreadable(err)
	}
	f.read++
	// Un elemento que no cabe lo dirá el hilo de su issue, al que le faltará: aquí no se sabe de quién es.
	skipped := g.Oversized()
	h, err := g.list(ctx, f.next, func(raw json.RawMessage) error {
		var c struct {
			ghComment
			IssueURL string `json:"issue_url"`
		}
		if err := json.Unmarshal(raw, &c); err != nil {
			return g.unreadable(err)
		}
		if number, err := strconv.Atoi(path.Base(c.IssueURL)); err == nil && number > 0 {
			f.add(number, c.neutral())
		}
		return nil
	})
	g.mu.Lock()
	g.oversized = skipped
	g.mu.Unlock()
	if q := u.Query(); errors.Is(err, errPageSize) && smaller(q) {
		u.RawQuery = q.Encode()
		f.next = u.String()
		return nil
	}
	if err != nil {
		return err
	}
	f.next = nextLink(h.Values("Link"))
	f.ended = f.next == ""
	g.aheadFeed(h)
	return nil
}

// aheadFeed pide por delante las páginas siguientes de la lista, sin pasar de las que la regla de arriba dejaría leer.
func (g *GitHub) aheadFeed(h http.Header) {
	f := g.feed
	n := min(aheadPages, f.saved+feedSlack-f.read)
	u, err := url.Parse(f.next)
	if f.next == "" || n <= 0 || err != nil {
		return
	}
	q := u.Query()
	page, perr := strconv.Atoi(q.Get("page"))
	last := lastPage(h)
	if perr != nil || last == 0 {
		g.prefetch(f.next)
		return
	}
	for p := page; p < page+n && p <= last; p++ {
		q.Set("page", strconv.Itoa(p))
		u.RawQuery = q.Encode()
		g.prefetch(u.String())
	}
}

// gather lee la lista hasta tener los comentarios de i; sin ok ni error, hay que pedir su hilo. Decide una sola vez.
func (g *GitHub) gather(ctx context.Context, i Issue) (ok bool, err error) {
	f := g.feed
	if fromList, done := f.chosen[i.Number]; done {
		return fromList, nil
	}
	if i.Comments > g.Max.Comments { // a uno tan largo lo corta su propio hilo
		f.chosen[i.Number] = false
		return false, nil
	}
	for len(f.wait[i.Number]) < i.Comments {
		if f.off || f.read >= f.saved+feedSlack || f.held >= g.Max.CommentBytes {
			f.chosen[i.Number] = false
			return false, nil
		}
		// Todo lo del issue es posterior a él: si lo leído va por detrás, se salta hasta ahí.
		from := i.CreatedAt.Add(-feedMargin)
		switch {
		case f.next == "" && !f.ended, !f.last.IsZero() && f.last.Before(from) && f.since.Before(from):
			g.restart(from)
		case f.ended:
			f.chosen[i.Number] = false
			return false, nil
		}
		if err := g.feedPage(ctx); err != nil {
			var rl *RateLimitError
			if errors.As(err, &rl) || errors.Is(err, ErrBudget) || ctx.Err() != nil { // los mismos frenos que un hilo
				return false, err
			}
			// GitHub no deja pasar de cierta página en las listas muy largas: se sigue desde lo último leído.
			if from := f.last.Add(-time.Second); from.After(f.since) {
				g.restart(from)
				continue
			}
			f.off = true
		}
	}
	f.saved++
	f.chosen[i.Number] = true
	return true, nil
}

// fromFeed da los comentarios del issue sacados de la lista del repositorio. Sin ok ni error, hay que pedir su hilo.
func (g *GitHub) fromFeed(ctx context.Context, i Issue) (list []Comment, ok bool, err error) {
	f := g.feed
	if f == nil || !f.pass(i.Number) {
		return nil, false, nil
	}
	defer f.drop(i.Number)
	if ok, err := g.gather(ctx, i); !ok {
		return nil, false, err
	}
	got := f.wait[i.Number]
	slices.SortFunc(got, func(a, b Comment) int { return cmp.Compare(a.ID, b.ID) }) // el orden de su hilo
	t := thread{max: g.Max}
	for _, c := range got {
		if err := t.add(c); err != nil {
			return t.all, true, err
		}
	}
	return t.all, true, nil
}
