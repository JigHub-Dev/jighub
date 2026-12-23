package web

// La suma SHA-256 de un archivo suelto (…/crudo/…?suma=sha256 y GET …/file?format=sha256). La del archivo del código entero está en
// code_descargas.go.

import (
	"crypto/sha256"
	"io"
	"net/http"
	"strings"
	"time"

	"jighub/internal/api"
)

// lineaDeSuma lee f entero y da su línea para «sha256sum -c».
func lineaDeSuma(f io.Reader, name string) (string, error) {
	sum := sha256.New()
	if _, err := io.Copy(sum, f); err != nil {
		return "", err
	}
	return api.SumLine(sum.Sum(nil), name), nil
}

// enviaSuma contesta esa línea como texto. hash es el del contenido en jig: con él la suma se pide de forma condicional. Quien llama
// ya miró el permiso.
func enviaSuma(w http.ResponseWriter, r *http.Request, hash, cache, line string) {
	h := w.Header()
	h.Set("Content-Type", "text/plain; charset=utf-8")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	h.Set("Cache-Control", cache)
	h.Set("ETag", `"`+hash+`-sha256"`)
	http.ServeContent(w, r, "", time.Time{}, strings.NewReader(line))
}
