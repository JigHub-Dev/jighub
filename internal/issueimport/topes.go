package issueimport

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"jighub/internal/conv"
	"jighub/internal/textos"
)

// El origen puede ser un servidor que escribe quien importa: nada de lo que manda se junta sin tope. Lo que no cabe queda fuera y se
// dice; lo ya guardado se queda.

// ErrLimit es «se llegó a un tope de la importación».
var ErrLimit = errors.New("se llegó a un tope de la importación")

// ErrBudget es el tope de todo lo descargado. También es ErrLimit, pero con él no se guarda nada a medias: lo que se estaba
// trayendo se vuelve a pedir en la próxima importación.
var ErrBudget = errors.New("se agotó lo que una importación puede descargar")

type budgetError struct{ msg string }

func (e *budgetError) Error() string   { return e.msg }
func (e *budgetError) Unwrap() []error { return []error{ErrBudget, ErrLimit} }

// errPageSize es «la respuesta no cabe»: se puede volver a pedir en páginas más pequeñas.
var errPageSize = errors.New("la respuesta no cabe")

type pageError struct{ msg string }

func (e *pageError) Error() string   { return e.msg }
func (e *pageError) Unwrap() []error { return []error{errPageSize, ErrLimit} }

// cursored dice si la lista la marca un cursor y no un número de página.
func cursored(q url.Values) bool {
	return q.Get("after") != "" || q.Get("cursor") != "" || q.Get("id_after") != ""
}

// smaller cambia q para pedir lo mismo en páginas diez veces menores (100, 10 y 1); false si ya no se puede.
func smaller(q url.Values) bool {
	per, err := strconv.Atoi(q.Get("per_page"))
	if err != nil || per <= 1 {
		return false
	}
	n := 1
	if per >= 10 && per%10 == 0 {
		n = per / 10
	}
	if cursored(q) { // la página la marca el cursor: un número de página al lado saltaría elementos
		q.Del("page")
	} else if page, err := strconv.Atoi(q.Get("page")); err == nil && page > 1 {
		q.Set("page", strconv.Itoa((page-1)*(per/n)+1))
	}
	q.Set("per_page", strconv.Itoa(n))
	return true
}

// maxSkips es cuántos elementos seguidos que no caben se saltan antes de dar la lista por imposible.
const maxSkips = 3

// skip avanza q más allá de un elemento que no cabe ni pidiéndolo solo; false si no se sabe cuál es el siguiente.
func skip(q url.Values) bool {
	if q.Get("per_page") != "1" || cursored(q) {
		return false
	}
	page, err := strconv.Atoi(q.Get("page"))
	if err != nil || page < 1 {
		page = 1
	}
	q.Set("page", strconv.Itoa(page+1))
	return true
}

func (c *Core) skipped() {
	c.mu.Lock()
	c.oversized++
	c.mu.Unlock()
}

// perPage es lo que se pide por página. El tope de una lista (Limits.Pages) son páginas de ese tamaño: asked cuenta lo que pide cada
// petición, así que achicar la página no achica el tope.
const perPage = 100

func asked(q url.Values) int {
	if n, err := strconv.Atoi(q.Get("per_page")); err == nil && n > 0 {
		return n
	}
	return perPage
}

// shortError acorta el texto de un error del origen sin perder lo que es.
type shortError struct{ err error }

func (e shortError) Error() string { return oneLine(e.err.Error()) }
func (e shortError) Unwrap() error { return e.err }

type limitError struct{ msg string }

func (e *limitError) Error() string { return e.msg }
func (e *limitError) Unwrap() error { return ErrLimit }

func limitf(format string, a ...any) error { return &limitError{fmt.Sprintf(format, a...)} }

// limited es limitf con el motivo en los dos idiomas.
func limited(say Frase) error { return &bilingual{say, &limitError{say.es()}} }

// Limits son los topes de una importación.
type Limits struct {
	PageBytes    int   // una respuesta
	ElementBytes int   // un elemento de una lista
	PageItems    int   // elementos de una página (se piden 100)
	Pages        int   // páginas de una lista
	ThreadPages  int   // páginas de los comentarios de un issue
	Comments     int   // comentarios de un issue
	CommentBytes int   // y lo que pesan juntos
	Issues       int   // issues nuevos o puestos al día en una importación
	AllComments  int   // comentarios en una importación
	Bytes        int64 // lo descargado en una importación
	Labels       int   // etiquetas distintas
	Milestones   int   // hitos distintos
}

// DefaultLimits deja pasar un repositorio grande de verdad; volver a importar sigue donde se quedó.
var DefaultLimits = Limits{
	PageBytes: 3 << 20, ElementBytes: 2 << 20, PageItems: 200, Pages: 2000, ThreadPages: 20, Comments: 1000, CommentBytes: 4 << 20,
	Issues: 50000, AllComments: 200000, Bytes: 1 << 30, Labels: 1000, Milestones: 1000,
}

const (
	// maxNested acota las listas dentro de un elemento (etiquetas, asignados y adjuntos de un issue).
	maxNested = 50
	// maxErrorBody es lo que se lee de una respuesta que no es 200, y maxHeaders de las cabeceras de cualquiera.
	maxErrorBody = 64 << 10
	maxHeaders   = 64 << 10
	// recheckEvery es cada cuántos issues se vuelve a mirar el permiso de quien importa, y recheckAfter cuánto vale como mucho.
	recheckEvery = 20
	recheckAfter = time.Minute
	// maxName acota un nombre de cuenta, y maxURL una dirección.
	maxName = 100
	maxURL  = 2000
)

// Clip corta un texto de origen a n bytes sin partir un carácter. Lo cortado es una copia: un trozo del original lo retendría
// entero en memoria.
func Clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return strings.Clone(s[:n])
}

// Bounded es una lista de dentro de un elemento: se leen las primeras y una más, que solo dice que había más (capped la
// quita), y el resto se descarta sin construirlo.
type Bounded[T any] []T

// UnmarshalJSON implementa json.Unmarshaler.
func (b *Bounded[T]) UnmarshalJSON(data []byte) error {
	*b = nil
	dec := json.NewDecoder(bytes.NewReader(data))
	t, err := dec.Token()
	if err != nil || t == nil {
		return err
	}
	if t != json.Delim('[') {
		return errors.New("se esperaba una lista")
	}
	for len(*b) <= maxNested && dec.More() {
		var v T
		if err := dec.Decode(&v); err != nil {
			return err
		}
		*b = append(*b, v)
	}
	return nil
}

// capped deja en maxNested una lista de dentro de un elemento y dice si había más.
func capped[T any](l Bounded[T]) (Bounded[T], bool) {
	if len(l) > maxNested {
		return l[:maxNested], true
	}
	return l, false
}

// thread junta los comentarios de un issue hasta sus topes.
type thread struct {
	all   []Comment
	bytes int
	max   Limits
}

func (t *thread) add(c Comment) error {
	c.Body, c.Author, c.URL = Clip(c.Body, conv.MaxBody), Clip(c.Author, maxName), Clip(c.URL, maxURL)
	if len(t.all) >= t.max.Comments {
		return limited(say1(textos.IssuesIImpSoloPrimeros, len(t.all)))
	}
	if t.bytes+len(c.Body) > t.max.CommentBytes {
		return limited(say2(textos.IssuesIImpComentariosGrandes, int(t.max.CommentBytes>>20), len(t.all)))
	}
	t.bytes += len(c.Body)
	t.all = append(t.all, c)
	return nil
}

type pageEndKey struct{}

// pageEnd avisa, al acabar una página de la lista de issues, a quien la pidió: lo que junte se guarda antes de pedir otra.
func pageEnd(ctx context.Context) error {
	if end, ok := ctx.Value(pageEndKey{}).(func() error); ok {
		return end()
	}
	return nil
}

// list lee una página que es una lista y entrega sus elementos de uno en uno. El elemento que pasa de ElementBytes se salta y se
// cuenta (Oversized).
func (c *Core) list(ctx context.Context, rawURL string, each func(json.RawMessage) error) (http.Header, error) {
	return c.listN(ctx, rawURL, c.Max.PageItems, each)
}

// listN es list con otro tope de elementos, para las listas que un origen entrega enteras de una vez.
func (c *Core) listN(ctx context.Context, rawURL string, items int, each func(json.RawMessage) error) (http.Header, error) {
	h, body, err := c.fetch(ctx, rawURL)
	if err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	t, err := dec.Token()
	if err != nil {
		return nil, c.unreadable(err)
	}
	if t == nil {
		return h, nil
	}
	if t != json.Delim('[') {
		return nil, c.unreadable(errors.New("se esperaba una lista"))
	}
	for n := 0; dec.More(); n++ {
		if n >= items {
			return nil, limited(say2(textos.IssuesIImpPagina, c.name, items))
		}
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return nil, c.unreadable(err)
		}
		if len(raw) > c.Max.ElementBytes {
			c.mu.Lock()
			c.oversized++
			c.mu.Unlock()
			continue
		}
		if err := each(raw); err != nil {
			return nil, err
		}
	}
	return h, nil
}

// Oversized es cuántos elementos se saltaron por pasar del tamaño máximo.
func (c *Core) Oversized() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.oversized
}

// Limits son los topes de este cliente.
func (c *Core) Limits() Limits { return c.Max }
