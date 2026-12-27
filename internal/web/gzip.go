package web

import (
	"bufio"
	"compress/gzip"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
)

// Comprimir con gzip lo que jighub genera (HTML, JSON, texto): un diff de rango pasa de 1,5 MB a ~150 KB y una carpeta con
// cientos de archivos de 225 KB a ~20 KB. Los estáticos del build ya salen precomprimidos (.br/.gz), y los flujos SSE no se
// tocan (necesitan Flush inmediato). Lo que ya trae Content-Encoding, lo que no es texto y las respuestas chicas se dejan como están.

// gzipMinBytes es el tamaño bajo el cual comprimir no compensa (cabecera gzip de 18 bytes + CPU).
const gzipMinBytes = 1024

var gzipPool = sync.Pool{New: func() any {
	zw, _ := gzip.NewWriterLevel(nil, gzip.BestSpeed+3) // nivel 4: ~95 % del tamaño del 6 con la mitad de CPU
	return zw
}}

// compressible dice si un Content-Type vale la pena comprimir.
func compressible(ct string) bool {
	ct = strings.ToLower(ct)
	switch {
	case strings.HasPrefix(ct, "text/event-stream"):
		return false
	case strings.HasPrefix(ct, "text/"), strings.HasPrefix(ct, "application/json"), strings.HasPrefix(ct, "application/javascript"),
		strings.HasPrefix(ct, "image/svg+xml"), strings.HasPrefix(ct, "application/xml"), strings.Contains(ct, "+json"):
		return true
	}
	return false
}

func acceptsGzip(r *http.Request) bool {
	for _, part := range strings.Split(r.Header.Get("Accept-Encoding"), ",") {
		name, params, _ := strings.Cut(strings.TrimSpace(part), ";")
		if !strings.EqualFold(strings.TrimSpace(name), "gzip") {
			continue
		}
		if _, q, ok := strings.Cut(params, "q="); ok {
			if v, err := strconv.ParseFloat(strings.TrimSpace(q), 64); err == nil && v <= 0 {
				return false
			}
		}
		return true
	}
	return false
}

// gzipper comprime la respuesta cuando conviene. Decide en la primera escritura (ahí ya están el Content-Type y el código).
type gzipper struct {
	http.ResponseWriter
	zw      *gzip.Writer
	decided bool
	buf     []byte // lo escrito antes de decidir si pasa del mínimo
	code    int
}

func (g *gzipper) WriteHeader(code int) {
	if g.decided || g.code != 0 {
		return
	}
	g.code = code
	// 1xx, 204, 304 y redirecciones no llevan cuerpo que comprimir; el resto espera a ver el tamaño.
	if code < 200 || code == http.StatusNoContent || code == http.StatusNotModified || (code >= 300 && code < 400) {
		g.decided = true
		g.ResponseWriter.WriteHeader(code)
	}
}

func (g *gzipper) Write(p []byte) (int, error) {
	if g.decided {
		if g.zw != nil {
			return g.zw.Write(p)
		}
		return g.ResponseWriter.Write(p)
	}
	if g.code == 0 {
		g.code = http.StatusOK
	}
	h := g.Header()
	if h.Get("Content-Encoding") != "" || !compressible(h.Get("Content-Type")) && h.Get("Content-Type") != "" || h.Get("Content-Range") != "" {
		g.passthrough()
		return g.ResponseWriter.Write(p)
	}
	g.buf = append(g.buf, p...)
	if len(g.buf) < gzipMinBytes {
		return len(p), nil
	}
	g.start()
	return len(p), nil
}

// passthrough fija la decisión de no comprimir y emite lo pendiente.
func (g *gzipper) passthrough() {
	g.decided = true
	g.ResponseWriter.WriteHeader(g.code)
	if len(g.buf) > 0 {
		_, _ = g.ResponseWriter.Write(g.buf)
		g.buf = nil
	}
}

// start empieza a comprimir y vuelca lo acumulado.
func (g *gzipper) start() {
	g.decided = true
	h := g.Header()
	if h.Get("Content-Type") == "" {
		h.Set("Content-Type", http.DetectContentType(g.buf))
	}
	h.Del("Content-Length")
	h.Set("Content-Encoding", "gzip")
	if et := h.Get("ETag"); et != "" && !strings.HasPrefix(et, "W/") {
		h.Set("ETag", "W/"+et) // el cuerpo ya no es el mismo byte a byte
	}
	g.ResponseWriter.WriteHeader(g.code)
	g.zw = gzipPool.Get().(*gzip.Writer)
	g.zw.Reset(g.ResponseWriter)
	_, _ = g.zw.Write(g.buf)
	g.buf = nil
}

// finish cierra la respuesta: si nunca pasó del mínimo se emite tal cual; si se comprimió, se cierra el flujo gzip.
func (g *gzipper) finish() {
	if !g.decided {
		if g.code == 0 {
			return // el manejador no escribió nada: net/http pondrá su 200 vacío
		}
		g.passthrough()
		return
	}
	if g.zw != nil {
		_ = g.zw.Close()
		g.zw.Reset(nil)
		gzipPool.Put(g.zw)
		g.zw = nil
	}
}

// Flush deja pasar el vaciado a quien lo pida (SSE, respuestas largas). Una respuesta indecisa se resuelve primero.
func (g *gzipper) Flush() {
	if !g.decided {
		if g.code == 0 {
			g.code = http.StatusOK
		}
		h := g.Header()
		if h.Get("Content-Encoding") != "" || !compressible(h.Get("Content-Type")) {
			g.passthrough()
		} else if len(g.buf) > 0 {
			g.start()
		} else {
			g.passthrough() // sin cuerpo todavía: es un flujo; no se comprime
		}
	}
	if g.zw != nil {
		_ = g.zw.Flush()
	}
	if f, ok := g.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (g *gzipper) Unwrap() http.ResponseWriter { return g.ResponseWriter }

func (g *gzipper) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	if h, ok := g.ResponseWriter.(http.Hijacker); ok {
		return h.Hijack()
	}
	return nil, nil, http.ErrNotSupported
}

// compress envuelve a next: comprime con gzip las respuestas de texto de los clientes que lo aceptan.
func compress(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// /v2/: docker comprueba el tamaño y el digest de cada manifiesto tal como se subió.
		if r.Method == http.MethodHead || !acceptsGzip(r) || strings.HasPrefix(r.URL.Path, "/static/") || strings.HasPrefix(r.URL.Path, ociPrefix) {
			next.ServeHTTP(w, r)
			return
		}
		w.Header().Add("Vary", "Accept-Encoding")
		g := &gzipper{ResponseWriter: w}
		next.ServeHTTP(g, r)
		g.finish() // sin defer: tras un pánico (una respuesta cortada) el gzip no se cierra como si estuviera entero
	})
}
