package web

import (
	"net/http"
	"strings"
)

// Con hx-boost (ui/shell.templ) htmx pide por XHR cualquier enlace del sitio y pinta como HTML lo que llegue. Un archivo de
// texto, un adjunto o un SVG escritos por otra persona serían entonces marcado con atributos hx-* que actúan con la sesión
// de quien mira; en un XHR el sandbox y el nosniff de esas respuestas no cuentan.
//
// htmxOnlyPages lo niega por defecto, sin lista de rutas: a una petición de htmx solo le llega el cuerpo de una página de
// jighub (text/html sin Content-Disposition). De cualquier otra respuesta que htmx pintaría (2xx) recibe un HX-Redirect sin
// contenido y el navegador la abre como una navegación normal. La otra capa está en el cliente (web/src/js/paginas.js).
func htmxOnlyPages(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hx := r.Header.Get("HX-Request") != "" || r.Header.Get("HX-History-Restore-Request") != ""
		if hx {
			// Sin 304 ni rangos: el navegador completaría la respuesta con un cuerpo guardado que aquí no se puede mirar.
			r.Header = r.Header.Clone()
			for _, k := range []string{"If-None-Match", "If-Modified-Since", "If-Range", "Range"} {
				r.Header.Del(k)
			}
		}
		p := &pageWriter{ResponseWriter: w, r: r, hx: hx}
		next.ServeHTTP(p, r)
		p.finish()
	})
}

// pageWriter decide con las cabeceras ya puestas, antes de que salga ninguna. Un 2xx sin Content-Type espera a la primera
// escritura: sin cuerpo no hay nada que pintar (respuestas que solo traen HX-Trigger o HX-Refresh).
type pageWriter struct {
	http.ResponseWriter
	r       *http.Request
	hx      bool
	pending int // código 2xx retenido hasta saber si hay cuerpo
	decided bool
	blocked bool
}

// isPage dice si lo que se va a enviar es una página (o un fragmento) de jighub y no un contenido que se sirve tal cual.
func isPage(h http.Header) bool {
	ct, _, _ := strings.Cut(h.Get("Content-Type"), ";")
	return strings.EqualFold(strings.TrimSpace(ct), "text/html") && h.Get("Content-Disposition") == ""
}

func (p *pageWriter) WriteHeader(code int) {
	if p.decided || code < 200 {
		p.ResponseWriter.WriteHeader(code)
		return
	}
	h := p.Header()
	switch {
	case code >= 300 || code == http.StatusNoContent || isPage(h):
		p.pass(code)
	case h.Get("Content-Type") == "" && h.Get("Content-Disposition") == "":
		p.pending = code
	default:
		p.refuse(code)
	}
}

func (p *pageWriter) pass(code int) {
	p.decided, p.pending = true, 0
	p.ResponseWriter.WriteHeader(code)
}

// refuse es la respuesta 2xx que no es una página. Vary evita que la copia que el navegador guardó al abrirla directamente
// se le entregue después a htmx (y al revés).
func (p *pageWriter) refuse(code int) {
	h := p.Header()
	h.Add("Vary", "HX-Request")
	if !p.hx {
		p.pass(code)
		return
	}
	p.decided, p.blocked, p.pending = true, true, 0
	for _, k := range []string{"Content-Type", "Content-Disposition", "Content-Length", "Content-Encoding", "Content-Range",
		"Accept-Ranges", "ETag", "Last-Modified", "X-Checksum-SHA256"} {
		h.Del(k)
	}
	h.Set("Cache-Control", "no-store")
	switch p.r.Method {
	case http.MethodGet, http.MethodHead:
		// Con una sola barra delante: «//otro.sitio» sería una dirección a otro servidor.
		h.Set("HX-Redirect", "/"+strings.TrimLeft(p.r.URL.RequestURI(), `/\`))
	default:
		h.Set("HX-Refresh", "true") // no se repite una escritura como lectura
	}
	p.ResponseWriter.WriteHeader(http.StatusOK)
}

func (p *pageWriter) Write(b []byte) (int, error) {
	if !p.decided {
		if p.pending == 0 {
			p.WriteHeader(http.StatusOK)
		}
		if p.pending != 0 {
			if len(b) == 0 {
				return 0, nil
			}
			p.refuse(p.pending) // cuerpo sin tipo declarado: no es una página
		}
	}
	if p.blocked {
		return 0, http.ErrBodyNotAllowed // quien transmite deja de leer
	}
	return p.ResponseWriter.Write(b)
}

// finish suelta el código retenido de una respuesta que no escribió nada.
func (p *pageWriter) finish() {
	if !p.decided && p.pending != 0 {
		p.pass(p.pending)
	}
}

func (p *pageWriter) Flush() {
	if !p.decided {
		if p.pending == 0 {
			p.WriteHeader(http.StatusOK)
		}
		if p.pending != 0 {
			p.pass(p.pending)
		}
	}
	if f, ok := p.ResponseWriter.(http.Flusher); ok && !p.blocked {
		f.Flush()
	}
}

// Unwrap deja que http.ResponseController llegue a la conexión.
func (p *pageWriter) Unwrap() http.ResponseWriter { return p.ResponseWriter }
