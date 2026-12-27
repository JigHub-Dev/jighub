// Package imgproxy sirve las imágenes externas de un README, una nota de versión o un comentario: el lector las pide a
// jighub, no a la máquina de un tercero (que así no conoce su IP ni qué está leyendo), y la CSP no se abre a la red.
//
// Cada dirección va firmada y caduca: solo se descarga lo que jighub escribió hace poco en una página, no sirve de proxy
// abierto. Las descargas tienen además un tope por dominio de destino (hosts.go). La descarga
// usa netguard (nada de redes internas, ni con redirecciones ni con un nombre que apunta adentro), con tope de tamaño y de
// tiempo, y el tipo se decide por el contenido. Un SVG se sirve sin poder ejecutar nada.
package imgproxy

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"jighub/internal/netguard"
	"jighub/internal/secretbox"
	"jighub/internal/tope"
)

const (
	// Path es la ruta pública del proxy.
	Path = "/img"

	maxBytes    = 5 << 20
	cacheTTL    = time.Hour
	failTTL     = 5 * time.Minute
	maxParallel = 16
	// maxPerClient es cuántas de esas descargas puede tener a la vez una misma dirección (IPv6: su /64); las demás suyas
	// esperan. Lo que ya está en la caché no cuenta.
	maxPerClient = 4
	maxURL       = 2048
	// signedDays es cuántos días vale una firma, contados por días UTC enteros para que la dirección de una imagen no cambie
	// en cada visita (y la caché del navegador sirva).
	signedDays = 7
)

var cacheBytes = int(tope.OwnCaches.Images)

var errNotImage = errors.New("no es una imagen admitida") // idioma: no: respuesta de una imagen, no la lee nadie

// Proxy descarga, comprueba y guarda imágenes.
type Proxy struct {
	key    []byte
	old    [][]byte // de la clave anterior mientras se rota: solo verifican
	client *http.Client
	now    func() time.Time
	origin *url.URL // el de este jighub; nil, sin saberlo

	// PerHostPerMinute es cuántas descargas por minuto admite cada dominio de destino (y con ello, a lo sumo,
	// bytesPerHostPerMinute bytes); 0, sin tope. Se fija al arrancar.
	PerHostPerMinute int

	mu      sync.Mutex
	hosts   map[string]*hostUse
	running int            // descargas en curso
	clients map[string]int // y cuántas de cada quien pide
	freed   chan struct{}  // se cierra y se rehace al soltar una
	items   map[string]*entry
	size    int
}

type entry struct {
	body  []byte
	ctype string
	fail  bool
	until time.Time
	used  time.Time
}

// New arma el proxy. secret es la clave maestra de la instalación (de ella se deriva la de firma, para no reutilizarla).
// allowPrivate abre las redes privadas: solo para pruebas.
func New(secret []byte, allowPrivate bool) *Proxy {
	derive := func(master []byte) []byte {
		m := hmac.New(sha256.New, master)
		m.Write([]byte("jighub image proxy v1"))
		return m.Sum(nil)
	}
	var old [][]byte
	for _, master := range secretbox.Claves(secret)[1:] {
		old = append(old, derive(master))
	}
	p := &Proxy{key: derive(secret), old: old, now: time.Now, items: map[string]*entry{}, hosts: map[string]*hostUse{}, clients: map[string]int{}, freed: make(chan struct{})}
	p.client = &http.Client{
		Transport: netguard.Transport(allowPrivate),
		Timeout:   10 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) > 4 || (req.URL.Scheme != "https" && req.URL.Scheme != "http") || (via[0].URL.Scheme == "https" && req.URL.Scheme != "https") {
				return http.ErrUseLastResponse
			}
			// Una redirección es otra descarga para su destino: si no, un origen propio serviría para saltarse el tope de otro.
			if req.URL.Hostname() != via[len(via)-1].URL.Hostname() {
				if err := p.takeHost(req.URL.Hostname()); err != nil {
					return err
				}
			}
			req.Header.Del("Referer")
			return nil
		},
	}
	return p
}

func (p *Proxy) sign(raw string, expires int64) string { return signWith(p.key, raw, expires) }

func signWith(key []byte, raw string, expires int64) string {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(strconv.FormatInt(expires, 10) + "\n" + raw))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil)[:16])
}

func (p *Proxy) today() int64 { return p.now().Unix() / 86400 }

// signed dice si la firma es de esa dirección y aún no caducó.
func (p *Proxy) signed(raw, expires, sig string) bool {
	e, err := strconv.ParseInt(expires, 10, 64)
	if err != nil || !slices.ContainsFunc(append([][]byte{p.key}, p.old...), func(key []byte) bool {
		return hmac.Equal([]byte(sig), []byte(signWith(key, raw, e)))
	}) {
		return false
	}
	return p.today() <= e
}

// SetOrigin dice cuál es el origen de este jighub. Se llama al arrancar.
func (p *Proxy) SetOrigin(base string) {
	if u, err := url.Parse(base); err == nil && u.Host != "" {
		p.origin = u
	}
}

// Own dice si raw es una imagen de este mismo jighub y devuelve su ruta: la pide el lector sin pasar por el proxy, que no
// llega a la propia máquina (netguard). Una ruta que empiece por «//» no vale: el navegador la leería como otro sitio.
func (p *Proxy) Own(raw string) (string, bool) {
	if p.origin == nil || !fetchable(raw) {
		return "", false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != p.origin.Scheme || !strings.EqualFold(u.Host, p.origin.Host) {
		return "", false
	}
	path := u.EscapedPath()
	if !strings.HasPrefix(path, "/") || strings.HasPrefix(path, "//") {
		return "", false
	}
	if u.RawQuery != "" {
		path += "?" + u.RawQuery
	}
	return path, true
}

// URL devuelve la dirección de jighub que sirve la imagen: la ruta si es de este sitio, el proxy si es de fuera; "" si no se
// puede pedir.
func (p *Proxy) URL(raw string) string {
	if !fetchable(raw) {
		return ""
	}
	if path, ok := p.Own(raw); ok {
		return path
	}
	e := p.today() + signedDays
	return Path + "?u=" + url.QueryEscape(raw) + "&e=" + strconv.FormatInt(e, 10) + "&s=" + p.sign(raw, e)
}

func fetchable(raw string) bool {
	if len(raw) > maxURL {
		return false
	}
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" && u.User == nil
}

// Fetch trae una imagen de fuera con las mismas comprobaciones que el proxy, para quien la va a guardar.
func (p *Proxy) Fetch(ctx context.Context, who, raw string) (body []byte, contentType string, err error) {
	if !fetchable(raw) {
		return nil, "", errNotImage
	}
	e, err := p.get(ctx, who, raw)
	if err != nil {
		return nil, "", err
	}
	if e.fail {
		return nil, "", errNotImage
	}
	return e.body, e.ctype, nil
}

// ServeHTTP entrega la imagen firmada.
func (p *Proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	raw := q.Get("u")
	if !fetchable(raw) || !p.signed(raw, q.Get("e"), q.Get("s")) {
		http.Error(w, "imagen no disponible", http.StatusForbidden) // idioma: no: respuesta de una imagen, no la lee nadie
		return
	}
	// HEAD no sale a buscar nada: contesta con lo que ya esté guardado o sin decir qué hay.
	if r.Method == http.MethodHead && p.cached(raw) == nil {
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusOK)
		return
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	e, err := p.get(r.Context(), tope.OriginKey(host), raw)
	var full *tope.MemoryError
	if errors.As(err, &full) { // no es fallo del origen: se puede volver a pedir
		full.SetHeader(w.Header())
		http.Error(w, full.UserMessageIn(r.Context()), full.Status())
		return
	}
	var busy *HostLimitError
	if errors.As(err, &busy) {
		w.Header().Set("Retry-After", strconv.Itoa(max(int(busy.Wait.Seconds()), 1)))
		w.Header().Set("Cache-Control", "no-store")
		http.Error(w, busy.Error(), http.StatusTooManyRequests)
		return
	}
	if err != nil || e.fail {
		w.Header().Set("Cache-Control", "private, max-age=300")
		http.Error(w, "imagen no disponible", http.StatusBadGateway) // idioma: no: respuesta de una imagen, no la lee nadie
		return
	}
	h := w.Header()
	h.Set("Content-Type", e.ctype)
	h.Set("X-Content-Type-Options", "nosniff")
	// Aunque alguien abra la dirección directamente, un SVG no ejecuta nada ni pide nada.
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; sandbox")
	h.Set("Content-Disposition", `inline; filename="imagen"`)
	h.Set("Cache-Control", "public, max-age=86400")
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(e.body))
}

func (p *Proxy) cached(raw string) *entry {
	now := time.Now()
	p.mu.Lock()
	defer p.mu.Unlock()
	if e := p.items[raw]; e != nil && now.Before(e.until) {
		e.used = now
		return e
	}
	return nil
}

// turn espera sitio para descargar: maxParallel en total, maxPerClient por quien pide y la última cuarta parte solo para
// quien no tiene ninguna descarga dentro, así unos pocos no llenan el proxy.
func (p *Proxy) turn(ctx context.Context, who string) (release func(), err error) {
	for {
		p.mu.Lock()
		mine := p.clients[who]
		if p.running < maxParallel && mine < maxPerClient && (mine == 0 || p.running < maxParallel-maxParallel/4) {
			p.running++
			p.clients[who]++
			p.mu.Unlock()
			return func() { p.leave(who) }, nil
		}
		freed := p.freed
		p.mu.Unlock()
		select {
		case <-freed:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

func (p *Proxy) leave(who string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.running--
	if p.clients[who]--; p.clients[who] == 0 {
		delete(p.clients, who)
	}
	close(p.freed)
	p.freed = make(chan struct{})
}

func (p *Proxy) get(ctx context.Context, who, raw string) (*entry, error) {
	if e := p.cached(raw); e != nil {
		return e, nil
	}
	release, err := p.turn(ctx, who)
	if err != nil {
		return nil, err
	}
	defer release()
	if e := p.cached(raw); e != nil {
		return e, nil
	}
	if u, err := url.Parse(raw); err == nil {
		if err := p.takeHost(u.Hostname()); err != nil {
			return nil, err
		}
	}
	now := time.Now()
	e, err := p.fetch(ctx, raw)
	if err != nil {
		var full *tope.MemoryError
		var busy *HostLimitError // el del destino de una redirección
		if ctx.Err() != nil || errors.As(err, &full) || errors.As(err, &busy) {
			return nil, err // quien pidió se fue o no había memoria: no es un fallo del origen
		}
		e = &entry{fail: true, until: now.Add(failTTL), used: now}
	}
	p.store(raw, e)
	return e, nil
}

func (p *Proxy) fetch(ctx context.Context, raw string) (*entry, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "jighub-img")
	req.Header.Set("Accept", "image/*")
	res, err := p.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, errNotImage
	}
	// Se pide memoria solo al traer de fuera (servir de la caché no aparta nada), por lo que anuncia el origen o, si no lo
	// dice, por el tope. El búfer se reserva de una vez para que no crezca doblándose.
	n := res.ContentLength
	if n > maxBytes {
		return nil, errNotImage
	}
	if n < 0 {
		n = maxBytes
	}
	_, release, err := tope.Heavy.Reserve(ctx, n+1<<20)
	if err != nil {
		return nil, err
	}
	defer release()
	buf := bytes.NewBuffer(make([]byte, 0, n+1+bytes.MinRead))
	if _, err := buf.ReadFrom(io.LimitReader(res.Body, n+1)); err != nil {
		return nil, err
	}
	body := buf.Bytes()
	p.spent(res.Request.URL.Hostname(), len(body))
	if int64(len(body)) > maxBytes {
		return nil, errNotImage
	}
	if res.ContentLength < 0 && len(body) < maxBytes/2 {
		body = bytes.Clone(body) // la caché no se queda el búfer del tope por una imagen pequeña
	}
	ct := Sniff(body)
	if ct == "" {
		return nil, errNotImage
	}
	return &entry{body: body, ctype: ct, until: time.Now().Add(cacheTTL), used: time.Now()}, nil
}

func (p *Proxy) store(key string, e *entry) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if old := p.items[key]; old != nil {
		p.size -= len(old.body)
	}
	p.items[key] = e
	p.size += len(e.body)
	for (p.size > cacheBytes || len(p.items) > 2000) && len(p.items) > 1 {
		var oldest string
		var at time.Time
		for k, v := range p.items {
			if k != key && (oldest == "" || v.used.Before(at)) {
				oldest, at = k, v.used
			}
		}
		p.size -= len(p.items[oldest].body)
		delete(p.items, oldest)
	}
}

// Sniff dice qué imagen es por sus primeros bytes («» si no es una admitida); lo que diga quien la entrega no cuenta.
func Sniff(b []byte) string {
	switch {
	case bytes.HasPrefix(b, []byte("\x89PNG\r\n\x1a\n")):
		return "image/png"
	case bytes.HasPrefix(b, []byte("\xff\xd8\xff")):
		return "image/jpeg"
	case bytes.HasPrefix(b, []byte("GIF87a")), bytes.HasPrefix(b, []byte("GIF89a")):
		return "image/gif"
	case len(b) > 12 && string(b[:4]) == "RIFF" && string(b[8:12]) == "WEBP":
		return "image/webp"
	case len(b) > 12 && string(b[4:8]) == "ftyp" && (string(b[8:12]) == "avif" || string(b[8:12]) == "avis"):
		return "image/avif"
	case bytes.HasPrefix(b, []byte{0, 0, 1, 0}):
		return "image/x-icon"
	}
	if isSVG(b) {
		return "image/svg+xml"
	}
	return ""
}

// isSVG reconoce un documento cuyo primer elemento es <svg>, tras declaración XML, comentarios y doctype.
func isSVG(b []byte) bool {
	head := string(b[:min(len(b), 4096)])
	head = strings.TrimPrefix(head, "\ufeff")
	for {
		head = strings.TrimLeft(head, " \t\r\n")
		var end string
		switch {
		case strings.HasPrefix(head, "<?"):
			end = "?>"
		case strings.HasPrefix(head, "<!--"):
			end = "-->"
		case strings.HasPrefix(head, "<!"):
			end = ">"
		default:
			return strings.HasPrefix(head, "<svg") && len(head) > 4 && strings.ContainsAny(head[4:5], " \t\r\n/>")
		}
		i := strings.Index(head, end)
		if i < 0 {
			return false
		}
		head = head[i+len(end):]
	}
}
