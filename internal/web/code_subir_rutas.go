package web

import (
	"errors"
	"fmt"
	"path"
	"regexp"
	"strings"

	"jighub/internal/nombres"
	"jighub/internal/udiff"
)

// Funciones puras de la subida desde el navegador: qué rutas se admiten, qué se deja fuera, qué parece un secreto y qué rutas de
// una misma subida chocan entre sí. web/src/islands/subir.js repite las listas para decirlo antes de subir; aquí es donde se exige.

// uploadSkipDirs son las carpetas que no se suben: lo regenerable y lo que es de git o de jig. Se comparan sin mayúsculas.
var uploadSkipDirs = map[string]bool{"node_modules": true, "target": true, "dist": true, ".git": true, ".jig": true, ".venv": true}

// uploadSkipFiles son los archivos que no se suben, también sin mayúsculas: la basura que deja el sistema, un `.git` o `.jig`
// sueltos (enlazan a otro repositorio) y `jig.toml`, que decide qué órdenes ejecuta el servidor.
var uploadSkipFiles = map[string]bool{".ds_store": true, "thumbs.db": true, ".git": true, ".jig": true, "jig.toml": true}

// uploadSkipped dice qué tramo de la ruta hace que no se suba; vacío si se sube.
func uploadSkipped(p string) string {
	segs := strings.Split(p, "/")
	for i, s := range segs {
		low := udiff.CanonicalName(s)
		switch {
		case i < len(segs)-1 && (uploadSkipDirs[low] || low == "jig.toml"):
			return s + "/"
		case i == len(segs)-1 && uploadSkipFiles[low]:
			return s
		}
	}
	return ""
}

// uploadSkipWhy explica por qué no se sube ese tramo.
func uploadSkipWhy(seg string) string {
	switch low := udiff.CanonicalName(strings.TrimSuffix(seg, "/")); low {
	case "jig.toml":
		return "jig.toml decide qué órdenes ejecuta el servidor: no se sube desde el navegador."
	case ".git", ".jig":
		return fmt.Sprintf("«%s» guarda los datos internos de %s: no es parte del código.", seg, strings.TrimPrefix(low, "."))
	}
	return fmt.Sprintf("«%s» se vuelve a generar solo o es del sistema.", seg)
}

// checkUploadPath es checkEditPath para un archivo que llega de fuera: además no recorta nada (subir no cambia nombres) ni admite
// espacios al borde de un tramo o caracteres invisibles.
func checkUploadPath(raw string) (string, error) {
	switch {
	case strings.TrimSpace(raw) != raw:
		return "", errors.New("El nombre empieza o termina con un espacio.")
	case nombres.Hidden(raw):
		return "", errors.New("El nombre lleva caracteres de control o invisibles.")
	}
	p, err := checkEditPath(raw)
	if err != nil {
		return "", err
	}
	for _, s := range strings.Split(p, "/") {
		if strings.TrimSpace(s) != s {
			return "", errors.New("Una carpeta o el archivo empieza o termina con un espacio.")
		}
	}
	return p, nil
}

var secretNames = regexp.MustCompile(`(?i)^(\.env(\..*)?|.*\.(pem|key|p12|pfx|ppk|jks|keystore)|id_(rsa|dsa|ecdsa|ed25519)|credentials(\..*)?|.*\.credentials|secrets?\.(json|ya?ml|toml|env|txt)|service[-_]?account.*\.json|\.(npmrc|netrc|pgpass|htpasswd))$`)

// secretName dice si el nombre de un archivo es de los que suelen guardar secretos.
func secretName(p string) bool { return secretNames.MatchString(path.Base(p)) }

var secretText = regexp.MustCompile(`-----BEGIN [A-Z0-9 ]*PRIVATE KEY( BLOCK)?-----|\bAKIA[0-9A-Z]{16}\b|\bgh[pousr]_[A-Za-z0-9]{36}\b|\bsk_live_[A-Za-z0-9]{24,}\b`)

// secretHead es cuánto se mira del principio de cada archivo.
const secretHead = 64 << 10

// secretContent dice si el principio de un archivo trae una clave privada o un token con forma conocida.
func secretContent(head []byte) bool { return secretText.Match(head) }

// UploadProblem es por qué una ruta no se puede subir.
type UploadProblem struct {
	Path string `json:"path"`
	Why  string `json:"why"`
}

// foldPath es udiff.FoldPath, la misma forma que usa el servicio de propuestas.
func foldPath(p string) string { return udiff.FoldPath(p) }

// Topes de las rutas, además de los de checkEditPath: con ellos, lo que se guarda por cada subida queda acotado.
const (
	uploadDepthMax = 32      // carpetas anidadas
	uploadPathsMax = 2 << 20 // bytes de todas las rutas de una subida juntas
)

// uploadPathLimit dice si una ruta pasa de largo o de profundidad; vacío si cabe.
func uploadPathLimit(p string) string {
	switch {
	case len(p) > maxEditPath:
		return fmt.Sprintf("La ruta es demasiado larga (hasta %d caracteres).", maxEditPath)
	case strings.Count(p, "/") > uploadDepthMax:
		return fmt.Sprintf("Tiene demasiadas carpetas una dentro de otra (hasta %d).", uploadDepthMax)
	}
	return ""
}

// uploadPathsLimit dice si las rutas juntas ocupan demasiado; vacío si caben.
func uploadPathsLimit(paths []string) string {
	n := 0
	for _, p := range paths {
		if n += len(p); n > uploadPathsMax {
			return fmt.Sprintf("Las rutas de estos archivos juntas pasan de %s. Sube menos archivos cada vez.", humanSize(uploadPathsMax))
		}
	}
	return ""
}

// uploadClashes son las rutas que no pueden entrar juntas: inválidas, de lo que no se sube, repetidas, que solo se diferencian en
// mayúsculas o acentos (en macOS y Windows serían el mismo archivo) o que son a la vez archivo y carpeta. Cada ruta se pliega una
// sola vez y sus carpetas son recortes de ella (y de su plegada), sin copias.
func uploadClashes(paths []string) (out []UploadProblem) {
	if why := uploadPathsLimit(paths); why != "" {
		return []UploadProblem{{"", why}}
	}
	files := map[string]string{} // ruta plegada de cada archivo -> la ruta
	dirs := map[string]string{}  // ruta plegada de cada carpeta -> la carpeta
	for _, p := range paths {
		if why := uploadPathLimit(p); why != "" {
			out = append(out, UploadProblem{p, why})
			continue
		}
		if _, err := checkUploadPath(p); err != nil {
			out = append(out, UploadProblem{p, err.Error()})
			continue
		}
		if s := uploadSkipped(p); s != "" {
			out = append(out, UploadProblem{p, "No se sube: " + uploadSkipWhy(s)})
			continue
		}
		folded := foldPath(p)
		if other, ok := files[folded]; ok {
			why := "Está dos veces en la selección."
			if other != p {
				why = fmt.Sprintf("Choca con «%s»: solo se diferencian en mayúsculas o acentos.", other)
			}
			out = append(out, UploadProblem{p, why})
			continue
		}
		if other, ok := dirs[folded]; ok {
			out = append(out, UploadProblem{p, fmt.Sprintf("Es un archivo, pero «%s/» es una carpeta de la misma selección.", other)})
			continue
		}
		bad := ""
		for i, j := 0, 0; bad == ""; {
			n, m := strings.IndexByte(p[i:], '/'), strings.IndexByte(folded[j:], '/')
			if n < 0 || m < 0 {
				break
			}
			i, j = i+n+1, j+m+1
			dir, key := p[:i-1], folded[:j-1]
			if other, ok := files[key]; ok {
				bad = fmt.Sprintf("Necesita la carpeta «%s/», pero «%s» es un archivo de la misma selección.", dir, other)
			} else if other, ok := dirs[key]; ok && other != dir {
				bad = fmt.Sprintf("Las carpetas «%s/» y «%s/» solo se diferencian en mayúsculas o acentos.", dir, other)
			} else if !ok {
				dirs[key] = dir
			}
		}
		if bad != "" {
			out = append(out, UploadProblem{p, bad})
			continue
		}
		files[folded] = p
	}
	return out
}
