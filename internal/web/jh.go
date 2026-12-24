package web

// jh servido por la propia instalación, igual en Docker, Kubernetes y el paquete de Linux: /jh/install.sh,
// /jh/version.json y /descargas/jh/<v>/. Los paquetes van en share/jh junto al binario (los deja scripts/release/jh.sh al
// construir). Apagado sin JIGHUB_JH=true: esas direcciones dan 404.

import (
	"bytes"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// jigInstaller es el instalador publicado de jig: baja jig y jigd de sus versiones de GitHub.
const jigInstaller = "https://raw.githubusercontent.com/jighub-dev/jig/main/tools/install.sh"

var (
	reJHVersion = regexp.MustCompile(`(?m)^JH_DEFAULT_VERSION='([0-9]+(?:-r[0-9]+)?)'$`)
	reJHPaquete = regexp.MustCompile(`^jh-(macos|linux)-(arm64|x86_64)\.tar\.gz(\.sha256)?$`)
)

// jhDir es la carpeta de los paquetes, o «» si está apagado.
func jhDir() string {
	exe, err := os.Executable()
	if err != nil || os.Getenv("JIGHUB_JH") != "true" {
		return ""
	}
	return filepath.Join(filepath.Dir(exe), "..", "share", "jh")
}

// serveJH va antes de la sesión: instalar y actualizar jh no piden cuenta.
func serveJH(dir, base string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		// /install.sh es la orden de instalar jig que enseña la web. El paquete de Linux la contesta con Caddy antes de llegar
		// aquí; en Docker y Kubernetes no la contesta nadie más, y se manda al instalador publicado de jig.
		if p == "/install.sh" {
			http.Redirect(w, r, jigInstaller, http.StatusFound)
			return
		}
		if p != "/jh/install.sh" && p != "/jh/version.json" && !strings.HasPrefix(p, "/descargas/jh/") {
			next.ServeHTTP(w, r)
			return
		}
		var script []byte
		if dir != "" {
			script, _ = os.ReadFile(filepath.Join(dir, "install-jh.sh"))
		}
		m := reJHVersion.FindSubmatch(script)
		if m == nil {
			http.NotFound(w, r)
			return
		}
		v := string(m[1])
		switch p {
		case "/jh/install.sh":
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.Header().Set("Cache-Control", "public, max-age=300")
			con := "\nJH_DEFAULT_BASE='" + strings.TrimRight(base, "/") + "/descargas/jh'\n"
			_, _ = w.Write(bytes.Replace(script, []byte("\nJH_DEFAULT_BASE=''\n"), []byte(con), 1))
		case "/jh/version.json":
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Cache-Control", "public, max-age=300")
			_, _ = io.WriteString(w, `{"version":"`+v+`"}`+"\n")
		default:
			name, ok := strings.CutPrefix(p, "/descargas/jh/"+v+"/")
			if !ok || !reJHPaquete.MatchString(name) {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			http.ServeFile(w, r, filepath.Join(dir, name))
		}
	})
}
