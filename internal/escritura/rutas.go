// Package escritura es lo común a todo lo que escribe archivos de un proyecto a nombre de alguien: las reglas de las rutas, lo que
// hay en el tronco donde iría cada una y la entrada de varios archivos como un solo cambio (o una sola propuesta). Lo usan el editor
// y la subida de la web y la API (`POST …/commits`), así que la API no admite una ruta que la web rechace.
package escritura

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"jighub/internal/idioma"
	"jighub/internal/nombres"
	"jighub/internal/secretos"
	"jighub/internal/textos"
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

// CheckPath normaliza la ruta que escribe la persona y rechaza las que no valen. El texto del error se muestra tal cual (en la
// web, con idioma.Mensaje).
func CheckPath(raw string) (string, error) {
	p := strings.TrimSpace(raw)
	switch {
	case p == "":
		return "", idioma.NuevoError(textos.RevisionTroncoArchivoRutaVacia)
	case strings.HasPrefix(p, "/"):
		return "", idioma.NuevoError(textos.RevisionTroncoRutaDesdeRaiz)
	case strings.HasSuffix(p, "/"):
		return "", idioma.NuevoError(textos.RevisionTroncoRutaSinNombre)
	case strings.Contains(p, "\\"):
		return "", idioma.NuevoError(textos.RevisionTroncoRutaBarraInvertida)
	case len(p) > MaxPath:
		return "", idioma.NuevoError(textos.RevisionTroncoRutaLarga)
	case !utf8.ValidString(p):
		return "", idioma.NuevoError(textos.RevisionTroncoRutaNoUTF8)
	}
	for _, r := range p {
		if r < 0x20 || r == 0x7f {
			return "", idioma.NuevoError(textos.RevisionTroncoRutaControl)
		}
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return "", idioma.NuevoError(textos.RevisionTroncoRutaTramos)
		}
		if len(seg) > MaxSegment {
			return "", idioma.NuevoError(textos.RevisionTroncoRutaTramoLargo)
		}
	}
	if err := udiff.ValidPath(p); errors.Is(err, udiff.ErrHiddenRune) {
		return "", idioma.NuevoError(textos.RevisionTroncoRutaInvisibles)
	} else if err != nil {
		return "", idioma.NuevoError(textos.RevisionTroncoArchivoRutaReservada)
	}
	return p, nil
}

// CheckUploadPath es CheckPath para un archivo que llega de fuera: además no recorta nada (subir no cambia nombres) ni admite
// espacios al borde de un tramo o caracteres invisibles.
func CheckUploadPath(raw string) (string, error) {
	switch {
	case strings.TrimSpace(raw) != raw:
		return "", idioma.NuevoError(textos.RevisionTroncoNombreConEspacio)
	case nombres.Hidden(raw):
		return "", idioma.NuevoError(textos.RevisionTroncoNombreConControl)
	}
	p, err := CheckPath(raw)
	if err != nil {
		return "", err
	}
	for _, s := range strings.Split(p, "/") {
		if strings.TrimSpace(s) != s {
			return "", idioma.NuevoError(textos.RevisionTroncoTramoConEspacio)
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
func SkipWhy(seg string) string { return SkipWhyIn(spanish(), seg) }

// spanish es el contexto de lo que leen la API y MCP.
func spanish() context.Context { return idioma.Con(context.Background(), "es") }

// SkipWhyIn es SkipWhy en el idioma de ctx.
func SkipWhyIn(ctx context.Context, seg string) string {
	switch low := udiff.CanonicalName(strings.TrimSuffix(seg, "/")); low {
	case "jig.toml":
		return textos.RevisionTroncoNoSubeJigToml.T(ctx)
	case ".git", ".jig":
		return textos.RevisionTroncoNoSubeInterno.T(ctx, seg, strings.TrimPrefix(low, "."))
	}
	return textos.RevisionTroncoNoSubeGenerado.T(ctx, seg)
}

// Unscanned es lo que se dice de un archivo que pasa de SecretScanMax.
const Unscanned = "pesa más de 32 MiB y no se puede revisar entero" // idioma: no (se compara; en la web, UnscannedIn)

// UnscannedIn es Unscanned en el idioma de ctx.
func UnscannedIn(ctx context.Context) string { return textos.RevisionTroncoNoSeRevisaEntero.T(ctx) }

// SecretLine es la primera línea (desde 1) del archivo p que trae algo con forma de clave o contraseña (internal/secretos),
// y qué parece; 0 si no hay ninguna. Nunca devuelve el valor.
func SecretLine(p string, text []byte, except ...func(string) bool) (int, string) {
	found := secretos.Detectar(p, text, except...)
	if len(found) == 0 {
		return 0, ""
	}
	return found[0].Linea, found[0].Parece()
}

// Problem es por qué una ruta no se puede escribir.
type Problem struct {
	Path string `json:"path"`
	Why  string `json:"why"`
}

// PathLimit dice si una ruta pasa de largo o de profundidad; vacío si cabe.
func PathLimit(p string) string { return PathLimitIn(spanish(), p) }

// PathLimitIn es PathLimit en el idioma de ctx.
func PathLimitIn(ctx context.Context, p string) string {
	switch {
	case len(p) > MaxPath:
		return textos.RevisionTroncoRutaLarga.T(ctx)
	case strings.Count(p, "/") > DepthMax:
		return textos.RevisionTroncoRutaMuyHonda.T(ctx, DepthMax)
	}
	return ""
}

// PathsLimit dice si las rutas juntas ocupan demasiado; vacío si caben.
func PathsLimit(paths []string) string { return PathsLimitIn(spanish(), paths) }

// PathsLimitIn es PathsLimit en el idioma de ctx.
func PathsLimitIn(ctx context.Context, paths []string) string {
	n := 0
	for _, p := range paths {
		if n += len(p); n > PathsMax {
			return textos.RevisionTroncoRutasJuntas.T(ctx, fmt.Sprintf("%.1f", float64(PathsMax)/(1<<20)))
		}
	}
	return ""
}

// Clashes son las rutas que no pueden entrar juntas: inválidas, de lo que no se sube, repetidas, que solo se diferencian en
// mayúsculas o acentos (en macOS y Windows serían el mismo archivo) o que son a la vez archivo y carpeta. Cada ruta se pliega una
// sola vez y sus carpetas son recortes de ella (y de su plegada), sin copias.
func Clashes(paths []string) []Problem { return ClashesIn(spanish(), paths) }

// ClashesIn es Clashes con el porqué de cada ruta en el idioma de ctx.
func ClashesIn(ctx context.Context, paths []string) (out []Problem) {
	if why := PathsLimitIn(ctx, paths); why != "" {
		return []Problem{{"", why}}
	}
	files := map[string]string{} // ruta plegada de cada archivo -> la ruta
	dirs := map[string]string{}  // ruta plegada de cada carpeta -> la carpeta
	for _, p := range paths {
		if why := PathLimitIn(ctx, p); why != "" {
			out = append(out, Problem{p, why})
			continue
		}
		if _, err := CheckUploadPath(p); err != nil {
			out = append(out, Problem{p, idioma.Mensaje(ctx, err)})
			continue
		}
		if s := Skipped(p); s != "" {
			out = append(out, Problem{p, textos.RevisionTroncoNoSeSube.T(ctx, SkipWhyIn(ctx, s))})
			continue
		}
		folded := udiff.FoldPath(p)
		if other, ok := files[folded]; ok {
			why := textos.RevisionTroncoDosVeces.T(ctx)
			if other != p {
				why = textos.RevisionTroncoChocaConMayusculas.T(ctx, other)
			}
			out = append(out, Problem{p, why})
			continue
		}
		if other, ok := dirs[folded]; ok {
			out = append(out, Problem{p, textos.RevisionTroncoArchivoYCarpeta.T(ctx, other)})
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
				bad = textos.RevisionTroncoNecesitaCarpeta.T(ctx, dir, other)
			} else if other, ok := dirs[key]; ok && other != dir {
				bad = textos.RevisionTroncoCarpetasIguales.T(ctx, dir, other)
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
