package web

import (
	"bytes"
	"net/http"
	"path"
	"strings"
	"sync"

	"github.com/a-h/templ"

	"jighub/internal/web/estilos"
	"jighub/internal/web/static"
)

// cookieEstilos la pone web/src/js/estilos.js cuando el navegador ya tiene la hoja entera: lleva el nombre del archivo.
const cookieEstilos = "jighub_css"

var hojaApp = sync.OnceValue(func() estilos.Hoja {
	css, _ := static.Leer("app.css")
	return estilos.Leer(string(css))
})

// primeraPintura adelanta la primera pintura de quien aún no tiene app.css: en una carga de página entera, las reglas que
// pueden aplicarse a este documento van dentro del HTML y la hoja entera llega después sin frenar. Con ella ya en la caché,
// y en lo demás (htmx, un cliente que no es un navegador), la página sale con su enlace de siempre.
func primeraPintura(h http.Header, r *http.Request, pagina []byte) []byte {
	if r.Header.Get("Sec-Fetch-Dest") != "document" {
		return pagina
	}
	hoja := static.URL("app.css")
	if c, err := r.Cookie(cookieEstilos); err == nil && c.Value == path.Base(hoja) {
		return pagina
	}
	// Solo donde la política es la de una página corriente: las aisladas tienen la suya y no se tocan.
	const estilo = "style-src 'self';"
	csp, nonce := h.Get("Content-Security-Policy"), templ.GetNonce(r.Context())
	enlace := []byte(`<link rel="stylesheet" href="` + hoja + `">`)
	antes, despues, ok := bytes.Cut(pagina, enlace)
	reglas := []byte(nil)
	if ok && nonce != "" && strings.Contains(csp, estilo) {
		reglas = hojaApp().Para(pagina)
	}
	if len(reglas) == 0 {
		return pagina
	}
	h.Set("Content-Security-Policy", strings.Replace(csp, estilo, "style-src 'self' 'nonce-"+nonce+"';", 1))
	var b bytes.Buffer
	b.Grow(len(pagina) + len(reglas) + 200)
	b.Write(antes)
	b.WriteString(`<style nonce="` + nonce + `">`)
	b.Write(reglas)
	// media="print" hace que se descargue sin frenar; estilos.js la pone para todo al llegar.
	b.WriteString(`</style><link rel="stylesheet" href="` + hoja + `" media="print" data-resto>`)
	b.WriteString(`<noscript>`)
	b.Write(enlace)
	b.WriteString(`</noscript>`)
	b.Write(despues)
	return b.Bytes()
}
