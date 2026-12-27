package issueimport

// Lo que seguro, o casi, se va a pedir se trae mientras se escribe lo anterior: la página siguiente de las listas, los hilos
// que la lista de comentarios no va a cubrir, las relaciones y las imágenes. Las peticiones a la API solo se adelantan con
// cupo de sobra (sin token nunca: son 60 por hora), de pocas en pocas y sin pasar del ritmo que GitHub admite. Adelantar no
// guarda nada: cortar y volver a importar sigue igual.

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	aheadSlots   = 4        // peticiones a la API a la vez
	aheadPages   = 3        // páginas de la lista de comentarios por delante
	aheadQuota   = 200      // con menos cupo no se adelanta
	aheadBytes   = 16 << 20 // lo que puede esperar leído
	pictureSlots = 6        // imágenes a la vez: no cuentan en el cupo de la API
	// ghPerMinute es lo más que se pide a la API de GitHub en un minuto: admite 900 lecturas.
	ghPerMinute = 800
)

// early es lo pedido por delante, por dirección.
type early struct {
	ctx    context.Context
	cancel context.CancelFunc
	slots  chan struct{}
	wg     sync.WaitGroup

	mu   sync.Mutex
	room *sync.Cond // se avisa cuando se libera memoria o hay que parar
	got  map[string]*response
	held int
}

type response struct {
	done             chan struct{}
	header           http.Header
	body             []byte
	err              error
	started, dropped bool
}

func newEarly(ctx context.Context, slots int) *early {
	e := &early{slots: make(chan struct{}, slots), got: map[string]*response{}}
	e.ctx, e.cancel = context.WithCancel(ctx)
	e.room = sync.NewCond(&e.mu)
	return e
}

// start pide key con fetch cuando haya hueco. Un body nil sin error es «no se guarda»: se pedirá al usarlo.
func (e *early) start(key string, fetch func(context.Context) (http.Header, []byte, error)) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.ctx.Err() != nil || e.got[key] != nil {
		return
	}
	r := &response{done: make(chan struct{})}
	e.got[key] = r
	e.wg.Add(1)
	go func() {
		defer e.wg.Done()
		defer close(r.done)
		select {
		case e.slots <- struct{}{}:
			defer func() { <-e.slots }()
		case <-e.ctx.Done():
			return
		}
		e.mu.Lock()
		for e.held >= aheadBytes && !r.dropped && e.ctx.Err() == nil {
			e.room.Wait()
		}
		if r.dropped || e.ctx.Err() != nil {
			e.mu.Unlock()
			return
		}
		r.started = true
		e.mu.Unlock()
		h, body, err := fetch(e.ctx)
		e.mu.Lock()
		r.header, r.body, r.err = h, body, err
		if !r.dropped {
			e.held += len(body)
		}
		e.mu.Unlock()
	}()
}

// take da lo pedido por delante para key, esperando a que llegue. Sin ok hay que pedirlo ahora: no se había adelantado, aún
// no había empezado, no se guardó o falló (un corte de red pasado no debe contar). El aviso de cupo sí se da tal cual: pedirlo
// otra vez sería insistir.
func (e *early) take(ctx context.Context, key string) (r *response, ok bool, err error) {
	e.mu.Lock()
	r = e.got[key]
	delete(e.got, key)
	if r != nil && !r.started {
		r.dropped, r = true, nil
		e.room.Broadcast()
	}
	e.mu.Unlock()
	if r == nil {
		return nil, false, nil
	}
	select {
	case <-r.done:
	case <-ctx.Done():
		return nil, false, ctx.Err()
	}
	e.mu.Lock()
	e.held -= len(r.body)
	e.room.Broadcast()
	e.mu.Unlock()
	var limit *RateLimitError
	return r, r.err == nil && r.body != nil || errors.As(r.err, &limit), nil
}

// forget suelta lo adelantado cuya dirección cumple match: ya no se va a usar.
func (e *early) forget(match func(string) bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for key, r := range e.got {
		if !match(key) {
			continue
		}
		delete(e.got, key)
		select {
		case <-r.done:
			e.held -= len(r.body)
		default:
			r.dropped = true // lo que llegue no cuenta
		}
	}
	e.room.Broadcast()
}

// stop cancela lo que quede y espera a que termine.
func (e *early) stop() {
	e.mu.Lock()
	e.cancel()
	e.room.Broadcast()
	e.mu.Unlock()
	e.wg.Wait()
}

// ---- la API ----

// chainKey en el contexto pide por delante la página siguiente de cada respuesta.
type chainKey struct{}

// startAhead deja adelantar peticiones hasta stopAhead, dentro de ctx.
func (c *Core) startAhead(ctx context.Context) {
	if c.ahead == nil {
		c.ahead = newEarly(ctx, aheadSlots)
	}
}

// canAhead dice si queda cupo de sobra para pedir cosas antes de necesitarlas.
func (c *Core) canAhead() bool {
	if c.ahead == nil {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.remaining >= aheadQuota && !c.slowed
}

// addressKey es la dirección con los parámetros en orden: la que arma el servidor para la página siguiente y la de aquí son
// la misma.
func addressKey(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return rawURL
	}
	u.RawQuery = u.Query().Encode()
	return u.String()
}

func (c *Core) prefetch(rawURL string) {
	if rawURL == "" || !c.canAhead() {
		return
	}
	c.ahead.start(addressKey(rawURL), func(ctx context.Context) (http.Header, []byte, error) { return c.download(ctx, rawURL, nil) })
}

// pace espera lo justo para no pasar de perMinute peticiones en un minuto.
func (c *Core) pace(ctx context.Context) error {
	for {
		c.mu.Lock()
		now := time.Now()
		for len(c.sent) > 0 && now.Sub(c.sent[0]) >= time.Minute {
			c.sent = c.sent[1:]
		}
		if len(c.sent) < c.spec.perMinute {
			c.sent = append(c.sent, now)
			c.mu.Unlock()
			return nil
		}
		wait := time.Minute - now.Sub(c.sent[0])
		c.mu.Unlock()
		select {
		case <-ctx.Done():
			return c.transport(ctx, ctx.Err())
		case <-time.After(wait):
		}
	}
}

// ---- GitHub ----

// stopAhead cancela lo adelantado; lo llama quien importa al terminar.
func (g *GitHub) stopAhead() {
	if g.ahead != nil {
		g.ahead.stop()
		g.ahead = nil
	}
	if g.pictures != nil {
		g.pictures.stop()
		g.pictures = nil
	}
}

func (g *GitHub) threadURL(number int, rest string) string {
	return g.path("/issues/"+strconv.Itoa(number)+rest, url.Values{"per_page": {"100"}})
}

// expect adelanta lo que van a pedir estos issues nuevos, que son los siguientes: decide ya cuáles salen de la lista de
// comentarios y pide por delante los hilos de los demás y sus relaciones.
func (g *GitHub) expect(ctx context.Context, list []Issue) {
	for _, i := range list {
		if !g.canAhead() {
			return
		}
		if i.Comments > 0 && g.feed != nil && g.feed.open[i.Number] {
			fromList, err := g.gather(ctx, i)
			if err != nil { // lo dirá al pedir sus comentarios
				return
			}
			if !fromList {
				g.prefetch(g.threadURL(i.Number, "/comments"))
			}
		}
		if i.rel.children {
			g.prefetch(g.threadURL(i.Number, "/sub_issues"))
		}
		if i.rel.blockers {
			g.prefetch(g.threadURL(i.Number, "/dependencies/blocked_by"))
		}
	}
}

// warmPictures empieza a bajar las imágenes que enlazan estos textos, unas pocas a la vez. Lo que no quepa como imagen se
// vuelve a pedir al copiarlo, con su tope.
func (g *GitHub) warmPictures(ctx context.Context, texts map[int][]ImportedText, order []int) {
	for _, number := range order {
		for _, t := range texts[number] {
			for _, l := range textLinks(t.Body) {
				link, ok := g.upload(l.url)
				if !ok {
					continue
				}
				if g.pictures == nil {
					g.pictures = newEarly(ctx, pictureSlots)
				}
				g.pictures.start(link, func(ctx context.Context) (http.Header, []byte, error) {
					var data []byte
					err := g.follow(ctx, link, func(r io.Reader) (err error) {
						data, err = io.ReadAll(io.LimitReader(r, maxPictureDownload+1))
						return err
					})
					if err != nil || len(data) > maxPictureDownload {
						data = nil
					}
					return nil, data, err
				})
			}
		}
	}
}

// warmed es download1 usando lo que ya se hubiera bajado.
func (g *GitHub) warmed(ctx context.Context, link string, save func(io.Reader) error) error {
	if g.pictures != nil {
		l := leaseOf(ctx)
		l.drop()
		r, ok, err := g.pictures.take(ctx, link)
		if herr := l.hold(ctx); err == nil {
			err = herr
		}
		if err != nil {
			return err
		}
		if ok && r.err != nil {
			return r.err
		}
		if ok {
			return save(sizedBody{bytes.NewReader(r.body), int64(len(r.body))})
		}
	}
	return g.download1(ctx, link, save)
}

// secondaryLimit reconoce el 403 con el que GitHub pide ir más despacio sin agotar el cupo.
func secondaryLimit(body []byte) bool {
	return strings.Contains(strings.ToLower(string(body)), "secondary rate limit")
}

// lastPage es el número de la página marcada como última, o 0.
func lastPage(h http.Header) int {
	for _, v := range h.Values("Link") {
		for _, part := range strings.Split(v, ",") {
			address, rel, ok := strings.Cut(part, ";")
			if !ok || !strings.Contains(rel, `rel="last"`) {
				continue
			}
			if u, err := url.Parse(strings.Trim(strings.TrimSpace(address), "<>")); err == nil {
				n, _ := strconv.Atoi(u.Query().Get("page"))
				return n
			}
		}
	}
	return 0
}
