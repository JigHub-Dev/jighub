package netguard

import (
	"errors"
	"io"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"time"
)

// Proxy es un proxy HTTP en 127.0.0.1 para un proceso ajeno (git) que abre sus propias conexiones: todo lo que pide, también
// lo que le llega por una redirección, sale con Dialer. Las credenciales las pone el proceso (git las limita a la máquina del
// origen); por https pasan cifradas de punta a punta.
type Proxy struct {
	URL string

	srv     *http.Server
	tr      *http.Transport
	blocked atomic.Bool
}

// StartProxy abre el proxy. Quien lo abre lo cierra.
func StartProxy(allowPrivate bool) (*Proxy, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	d := Dialer(allowPrivate)
	tr := Transport(allowPrivate)
	tr.Proxy = nil
	tr.ResponseHeaderTimeout = 0 // un envío de git contesta cuando el origen termina de procesarlo; los plazos son de git
	p := &Proxy{URL: "http://" + ln.Addr().String(), tr: tr}
	p.srv = &http.Server{ReadHeaderTimeout: 10 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodConnect {
			up, err := d.DialContext(r.Context(), "tcp", r.Host)
			if err != nil {
				p.fail(w, err)
				return
			}
			tunnel(w, up)
			return
		}
		p.forward(w, r)
	})}
	go func() { _ = p.srv.Serve(ln) }()
	return p, nil
}

// Blocked dice si algo que pidió el proceso se rechazó por la política.
func (p *Proxy) Blocked() bool { return p.blocked.Load() }

// Close cierra el proxy. Los túneles abiertos se cierran cuando termina el proceso que los usa.
func (p *Proxy) Close() {
	_ = p.srv.Close()
	p.tr.CloseIdleConnections()
}

func (p *Proxy) fail(w http.ResponseWriter, err error) {
	code := http.StatusBadGateway
	if errors.Is(err, ErrBlocked) {
		p.blocked.Store(true)
		code = http.StatusForbidden
	}
	w.WriteHeader(code)
}

// forward sirve una petición http sin cifrar (solo con JIGHUB_IMPORT_ALLOW_HTTP). No sigue redirecciones: las ve el proceso.
func (p *Proxy) forward(w http.ResponseWriter, r *http.Request) {
	if !r.URL.IsAbs() || r.URL.Scheme != "http" {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	out := r.Clone(r.Context())
	out.RequestURI = ""
	out.Header.Del("Proxy-Authorization")
	out.Header.Del("Proxy-Connection")
	resp, err := p.tr.RoundTrip(out)
	if err != nil {
		p.fail(w, err)
		return
	}
	defer resp.Body.Close()
	for k, v := range resp.Header {
		w.Header()[k] = v
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
}

func tunnel(w http.ResponseWriter, up net.Conn) {
	hj, ok := w.(http.Hijacker)
	if !ok {
		_ = up.Close()
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	down, buf, err := hj.Hijack()
	if err != nil {
		_ = up.Close()
		return
	}
	var once sync.Once
	stop := func() { once.Do(func() { _ = up.Close(); _ = down.Close() }) }
	if _, err := down.Write([]byte("HTTP/1.1 200 Connection Established\r\n\r\n")); err != nil {
		stop()
		return
	}
	go func() {
		defer stop()
		_, _ = io.Copy(up, buf.Reader)
	}()
	go func() {
		defer stop()
		_, _ = io.Copy(down, up)
	}()
}
