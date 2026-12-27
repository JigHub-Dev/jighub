// Package static sirve el front compilado de jighub (CSS, JS, fuentes e iconos) desde el binario.
//
// La salida de web/build.mjs vive en dist/, fuera del tronco: la genera `bash scripts/generar.sh` antes de compilar.
// Los archivos llevan hash en el nombre: se sirven con caché de un año. Para enlazarlos desde un template usa URL("app.css").
package static

import (
	"embed"
	"encoding/json"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strings"

	"jighub/internal/textos"
)

// FS es la salida compilada tal cual (con el prefijo dist/).
//
//go:embed all:dist
var FS embed.FS

const prefijo = "/static/"

// tipos fija los Content-Type de lo que genera el build, sin depender de la tabla del sistema.
var tipos = map[string]string{
	".js":    "text/javascript; charset=utf-8",
	".css":   "text/css; charset=utf-8",
	".svg":   "image/svg+xml",
	".woff2": "font/woff2",
	".webp":  "image/webp",
	".json":  "application/json",
	".txt":   "text/plain; charset=utf-8",
}

var (
	dist     fs.FS
	manifest map[string]string
)

func init() {
	var err error
	dist, err = fs.Sub(FS, "dist")
	if err != nil {
		panic("static: dist no existe: " + err.Error())
	}
	b, err := fs.ReadFile(dist, "manifest.json")
	if err != nil {
		panic("static: falta dist/manifest.json; corre `bash scripts/generar.sh`: " + err.Error())
	}
	if err := json.Unmarshal(b, &manifest); err != nil {
		panic("static: manifest.json inválido: " + err.Error())
	}
}

// URL devuelve la ruta pública con hash de un archivo lógico del manifest, por ejemplo
// URL("app.css") == "/static/app-3FZ44QFD.css". Si el nombre no existe devuelve "/static/<nombre>" (404 visible, sin pánico).
func URL(logical string) string {
	if f, ok := manifest[logical]; ok {
		return prefijo + f
	}
	return prefijo + logical
}

// Leer devuelve el contenido de un archivo lógico del manifest.
func Leer(logical string) ([]byte, error) { return fs.ReadFile(dist, manifest[logical]) }

// Has dice si el manifest conoce ese nombre lógico.
func Has(logical string) bool {
	_, ok := manifest[logical]
	return ok
}

// Islands devuelve el JSON que el shell pone en <script type="application/json" id="islas">: {"diff":{"js":"…","css":"…"}}.
// Los archivos «marco-…» no son islas: los carga el marco aislado de los diagramas.
func Islands() string {
	m := map[string]map[string]string{}
	for logical := range manifest {
		if n, ok := strings.CutSuffix(logical, ".js"); ok && n != "app" && !strings.HasPrefix(n, "marco-") {
			e := map[string]string{"js": URL(logical)}
			if Has(n + ".css") {
				e["css"] = URL(n + ".css")
			}
			m[n] = e
		}
	}
	b, _ := json.Marshal(m)
	return string(b)
}

// Handler sirve los archivos bajo /static/. Móntalo con mux.Handle("/static/", static.Handler()).
// Los nombres con hash llevan "Cache-Control: public, max-age=31536000, immutable"; el resto (licencias, manifest) no se cachea.
// Si el cliente acepta br o gzip y hay copia precomprimida en dist, se sirve esa.
func Handler() http.Handler { return servir(dist) }

func servir(archivos fs.FS) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, textos.ErrorWebMetodo.T(r.Context()), http.StatusMethodNotAllowed)
			return
		}
		nombre := path.Clean(strings.TrimPrefix(r.URL.Path, prefijo))
		if nombre == "." || strings.HasPrefix(nombre, "..") || strings.HasSuffix(nombre, ".gz") || strings.HasSuffix(nombre, ".br") {
			http.NotFound(w, r)
			return
		}
		info, err := fs.Stat(archivos, nombre)
		if err != nil || info.IsDir() {
			http.NotFound(w, r)
			return
		}
		ext := path.Ext(nombre)
		if ct, ok := tipos[ext]; ok {
			w.Header().Set("Content-Type", ct)
		} else if ct := mime.TypeByExtension(ext); ct != "" {
			w.Header().Set("Content-Type", ct)
		}
		if conHashRe.MatchString(nombre) {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "no-cache")
		}
		w.Header().Add("Vary", "Accept-Encoding")
		w.Header().Set("X-Content-Type-Options", "nosniff")

		leer := nombre
		if ext != ".woff2" && ext != ".woff" && ext != ".webp" {
			ae := r.Header.Get("Accept-Encoding")
			for _, c := range []struct{ codigo, sufijo string }{{"br", ".br"}, {"gzip", ".gz"}} {
				if !acepta(ae, c.codigo) {
					continue
				}
				if _, err := fs.Stat(archivos, nombre+c.sufijo); err == nil {
					leer = nombre + c.sufijo
					w.Header().Set("Content-Encoding", c.codigo)
					break
				}
			}
		}
		f, err := archivos.Open(leer)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		defer f.Close()
		if rs, ok := f.(interface {
			Read([]byte) (int, error)
			Seek(int64, int) (int64, error)
		}); ok {
			// embed.FS entrega archivos con Seek: http.ServeContent maneja HEAD y rangos.
			st, _ := f.Stat()
			http.ServeContent(w, r, nombre, st.ModTime(), rs)
			return
		}
		http.NotFound(w, r)
	})
}

func acepta(cabecera, codigo string) bool {
	for _, parte := range strings.Split(cabecera, ",") {
		p := strings.TrimSpace(parte)
		if p == codigo || strings.HasPrefix(p, codigo+";") && !strings.Contains(p, "q=0") {
			return true
		}
	}
	return false
}
