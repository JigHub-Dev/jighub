// Package escritura es lo común a todo lo que escribe archivos de un proyecto a nombre de alguien: las reglas de las rutas, lo que
// hay en el tronco donde iría cada una y la entrada de varios archivos como un solo cambio (o una sola propuesta). Lo usan el editor
// y la subida de la web y la API (`POST …/commits`), así que la API no admite una ruta que la web rechace.
package escritura

import (
	"bytes"
	"errors"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"jighub/internal/nombres"
	"jighub/internal/udiff"
)

const (
	MaxPath    = 1024    // bytes de una ruta
	MaxSegment = 255     // bytes de cada tramo de una ruta
	DepthMax   = 32      // carpetas anidadas
	PathsMax   = 2 << 20 // bytes de todas las rutas de un envío juntas
	// SecretScanMax es hasta dónde se mira un archivo entero en busca de claves. Lo que pesa más no se puede asegurar y pide
	// confirmación, como una clave.
	SecretScanMax = 32 << 20
)

// CheckPath normaliza la ruta que escribe la persona y rechaza las que no valen. El texto del error se muestra tal cual.
func CheckPath(raw string) (string, error) {
	p := strings.TrimSpace(raw)
	switch {
	case p == "":
		return "", errors.New("Escribe la ruta del archivo, por ejemplo docs/guia.md.")
	case strings.HasPrefix(p, "/"):
		return "", errors.New("La ruta es relativa al proyecto: no empieces con «/».")
	case strings.HasSuffix(p, "/"):
		return "", errors.New("La ruta tiene que terminar en el nombre del archivo, no en «/».")
	case strings.Contains(p, "\\"):
		return "", errors.New("Usa «/» para separar carpetas, no «\\».")
	case len(p) > MaxPath:
		return "", fmt.Errorf("La ruta es demasiado larga (hasta %d caracteres).", MaxPath)
	case !utf8.ValidString(p):
		return "", errors.New("La ruta no es texto UTF-8 válido.")
	}
	for _, r := range p {
		if r < 0x20 || r == 0x7f {
			return "", errors.New("La ruta no puede llevar caracteres de control.")
		}
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return "", errors.New("La ruta no puede llevar «.», «..» ni tramos vacíos: escríbela como docs/guia.md.")
		}
		if len(seg) > MaxSegment {
			return "", fmt.Errorf("Un tramo de la ruta es demasiado largo (hasta %d caracteres).", MaxSegment)
		}
	}
	if err := udiff.ValidPath(p); errors.Is(err, udiff.ErrHiddenRune) {
		return "", errors.New("La ruta no puede llevar caracteres invisibles o que cambien el orden en que se lee.")
	} else if err != nil {
		return "", errors.New("Esa ruta está reservada: jig usa .jig y .git para sus cosas.")
	}
	return p, nil
}

// CheckUploadPath es CheckPath para un archivo que llega de fuera: además no recorta nada (subir no cambia nombres) ni admite
// espacios al borde de un tramo o caracteres invisibles.
func CheckUploadPath(raw string) (string, error) {
	switch {
	case strings.TrimSpace(raw) != raw:
		return "", errors.New("El nombre empieza o termina con un espacio.")
	case nombres.Hidden(raw):
		return "", errors.New("El nombre lleva caracteres de control o invisibles.")
	}
	p, err := CheckPath(raw)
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

// skipDirs son las carpetas que no se suben: lo regenerable y lo que es de git o de jig. Se comparan sin mayúsculas.
var skipDirs = map[string]bool{"node_modules": true, "target": true, "dist": true, ".git": true, ".jig": true, ".venv": true}

// skipFiles son los archivos que no se suben, también sin mayúsculas: la basura que deja el sistema, un `.git` o `.jig`
// sueltos (enlazan a otro repositorio) y `jig.toml`, que decide qué órdenes ejecuta el servidor.
var skipFiles = map[string]bool{".ds_store": true, "thumbs.db": true, ".git": true, ".jig": true, "jig.toml": true}

// Skipped dice qué tramo de la ruta hace que no se suba; vacío si se sube.
func Skipped(p string) string {
	segs := strings.Split(p, "/")
	for i, s := range segs {
		low := udiff.CanonicalName(s)
		switch {
		case i < len(segs)-1 && (skipDirs[low] || low == "jig.toml"):
			return s + "/"
		case i == len(segs)-1 && skipFiles[low]:
			return s
		}
	}
	return ""
}

// SkipWhy explica por qué no se sube ese tramo.
func SkipWhy(seg string) string {
	switch low := udiff.CanonicalName(strings.TrimSuffix(seg, "/")); low {
	case "jig.toml":
		return "jig.toml decide qué órdenes ejecuta el servidor: no se sube desde el navegador."
	case ".git", ".jig":
		return fmt.Sprintf("«%s» guarda los datos internos de %s: no es parte del código.", seg, strings.TrimPrefix(low, "."))
	}
	return fmt.Sprintf("«%s» se vuelve a generar solo o es del sistema.", seg)
}

var secretNames = regexp.MustCompile(`(?i)^(\.env(\..*)?|.*\.(pem|key|p12|pfx|ppk|jks|keystore)|id_(rsa|dsa|ecdsa|ed25519)|credentials(\..*)?|.*\.credentials|secrets?\.(json|ya?ml|toml|env|txt)|service[-_]?account.*\.json|\.(npmrc|netrc|pgpass|htpasswd))$`)

// SecretName dice si el nombre de un archivo es de los que suelen guardar secretos. `.env.example` no lo es, como para jig:
// está para decir qué variables hacen falta. Su contenido se mira como el de cualquiera.
func SecretName(p string) bool {
	base := path.Base(p)
	return udiff.FoldPath(base) != ".env.example" && secretNames.MatchString(base)
}

var secretText = regexp.MustCompile(`-----BEGIN [A-Z0-9 ]*PRIVATE KEY( BLOCK)?-----|\bAKIA[0-9A-Z]{16}\b|\bgh[pousr]_[A-Za-z0-9]{36}\b|\bsk_live_[A-Za-z0-9]{24,}\b`)

// Unscanned es lo que se dice de un archivo que pasa de SecretScanMax.
const Unscanned = "pesa más de 32 MiB y no se puede revisar entero"

// secretMarks son los trozos fijos de lo que busca secretText: sin ninguno no hace falta la expresión, que sobre un archivo
// grande es mucho más lenta.
var secretMarks = [][]byte{[]byte("PRIVATE KEY"), []byte("AKIA"), []byte("ghp_"), []byte("gho_"), []byte("ghu_"),
	[]byte("ghs_"), []byte("ghr_"), []byte("sk_live_")}

// secretMatches son las posiciones de todo lo que parece una clave o un token en text.
func secretMatches(text []byte) [][]int {
	if !slices.ContainsFunc(secretMarks, func(mark []byte) bool { return bytes.Contains(text, mark) }) {
		return nil
	}
	return secretText.FindAllIndex(text, -1)
}

// SecretContent dice si el texto trae una clave privada o un token con forma conocida.
func SecretContent(text []byte) bool { return len(secretMatches(text)) > 0 }

// SecretLine es la primera línea (desde 1) del texto que trae una clave o un token con forma conocida, y qué parece; 0 si no
// hay ninguna. Nunca devuelve el valor.
func SecretLine(text []byte) (int, string) {
	found := secretMatches(text)
	if len(found) == 0 {
		return 0, ""
	}
	loc := found[0]
	kind := "una clave privada"
	switch m := string(text[loc[0]:loc[1]]); {
	case strings.HasPrefix(m, "AKIA"):
		kind = "una clave de acceso de AWS"
	case strings.HasPrefix(m, "gh"):
		kind = "un token de GitHub"
	case strings.HasPrefix(m, "sk_live_"):
		kind = "una clave de pago en producción"
	}
	return 1 + bytes.Count(text[:loc[0]], []byte("\n")), kind
}

// Problem es por qué una ruta no se puede escribir.
type Problem struct {
	Path string `json:"path"`
	Why  string `json:"why"`
}

// PathLimit dice si una ruta pasa de largo o de profundidad; vacío si cabe.
func PathLimit(p string) string {
	switch {
	case len(p) > MaxPath:
		return fmt.Sprintf("La ruta es demasiado larga (hasta %d caracteres).", MaxPath)
	case strings.Count(p, "/") > DepthMax:
		return fmt.Sprintf("Tiene demasiadas carpetas una dentro de otra (hasta %d).", DepthMax)
	}
	return ""
}

// PathsLimit dice si las rutas juntas ocupan demasiado; vacío si caben.
func PathsLimit(paths []string) string {
	n := 0
	for _, p := range paths {
		if n += len(p); n > PathsMax {
			return fmt.Sprintf("Las rutas de estos archivos juntas pasan de %.1f MB. Sube menos archivos cada vez.", float64(PathsMax)/(1<<20))
		}
	}
	return ""
}

// Clashes son las rutas que no pueden entrar juntas: inválidas, de lo que no se sube, repetidas, que solo se diferencian en
// mayúsculas o acentos (en macOS y Windows serían el mismo archivo) o que son a la vez archivo y carpeta. Cada ruta se pliega una
// sola vez y sus carpetas son recortes de ella (y de su plegada), sin copias.
func Clashes(paths []string) (out []Problem) {
	if why := PathsLimit(paths); why != "" {
		return []Problem{{"", why}}
	}
	files := map[string]string{} // ruta plegada de cada archivo -> la ruta
	dirs := map[string]string{}  // ruta plegada de cada carpeta -> la carpeta
	for _, p := range paths {
		if why := PathLimit(p); why != "" {
			out = append(out, Problem{p, why})
			continue
		}
		if _, err := CheckUploadPath(p); err != nil {
			out = append(out, Problem{p, err.Error()})
			continue
		}
		if s := Skipped(p); s != "" {
			out = append(out, Problem{p, "No se sube: " + SkipWhy(s)})
			continue
		}
		folded := udiff.FoldPath(p)
		if other, ok := files[folded]; ok {
			why := "Está dos veces en la selección."
			if other != p {
				why = fmt.Sprintf("Choca con «%s»: solo se diferencian en mayúsculas o acentos.", other)
			}
			out = append(out, Problem{p, why})
			continue
		}
		if other, ok := dirs[folded]; ok {
			out = append(out, Problem{p, fmt.Sprintf("Es un archivo, pero «%s/» es una carpeta de la misma selección.", other)})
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
			out = append(out, Problem{p, bad})
			continue
		}
		files[folded] = p
	}
	return out
}
