package highlight

import (
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/lexers"
)

// lexers.Match prueba cientos de patrones por cada nombre (~2 ms): repartir por lenguajes un árbol de 10 000 archivos costaba
// 18 s de CPU y dejaba la portada lenta mientras tanto. Casi todos los patrones son «*.ext», así que dos nombres con la misma
// cola desde el primer punto dan el mismo lexer, salvo que alguno de los demás patrones (Makefile, CMakeLists.txt, bash_*…)
// reconozca el nombre; esos se guardan por el nombre entero.

// Las claves salen de nombres de archivo (contenido de un proyecto o dirección pedida): se recuerdan como mucho maxRecordados
// y de maxNombreRecordado bytes cada una. Al llegar al tope se vacía: lo que se usa vuelve a entrar y unas extensiones
// inventadas no dejan sin memoria a las demás.
const (
	maxRecordados      = 4096
	maxNombreRecordado = 255
)

var (
	recordados  sync.Map // cola o nombre -> chroma.Lexer (nil si no se conoce)
	nRecordados atomic.Int32
)

// sufijosIgnorados son los que chroma quita a un nombre antes de compararlo (copias de editor y de paquetes).
var sufijosIgnorados = []string{
	"~", ".bak", ".old", ".orig", ".dpkg-dist", ".dpkg-old", ".ucf-dist", ".ucf-new", ".ucf-old", ".rpmnew", ".rpmorig", ".rpmsave", ".in",
}

// patronesDeNombre son los patrones de chroma que no dependen solo de la extensión.
var patronesDeNombre = sync.OnceValue(func() []string {
	var out []string
	for _, l := range lexers.GlobalLexerRegistry.Lexers {
		c := l.Config()
		for _, glob := range slices.Concat(c.Filenames, c.AliasFilenames) {
			if !strings.HasPrefix(glob, "*.") || strings.Contains(glob[1:], "*") {
				out = append(out, glob)
			}
		}
	}
	return out
})

func reconocidoPorNombre(base string) bool {
	candidatos := []string{base}
	for _, suf := range sufijosIgnorados {
		if sin, ok := strings.CutSuffix(base, suf); ok {
			candidatos = append(candidatos, sin)
		}
	}
	for _, glob := range patronesDeNombre() {
		for _, c := range candidatos {
			if ok, _ := filepath.Match(glob, c); ok {
				return true
			}
		}
	}
	return false
}

// porPatron es lexers.Match con memoria.
func porPatron(name string) chroma.Lexer {
	base := path.Base(name)
	for _, ext := range []string{".geojson", ".topojson"} {
		if stem, ok := strings.CutSuffix(base, ext); ok {
			base = stem + ".json" // chroma no conoce la extensión
		}
	}
	key := base
	if i := strings.IndexByte(base, '.'); i >= 0 && !reconocidoPorNombre(base) {
		key = "*" + base[i:]
	}
	if v, ok := recordados.Load(key); ok {
		l, _ := v.(chroma.Lexer)
		return l
	}
	l := lexers.Match(base)
	if len(key) <= maxNombreRecordado {
		if nRecordados.Load() >= maxRecordados {
			recordados.Clear()
			nRecordados.Store(0)
		}
		// Clone: key puede ser un trozo de name y retendría la cadena entera.
		if _, ya := recordados.LoadOrStore(strings.Clone(key), l); !ya {
			nRecordados.Add(1)
		}
	}
	return l
}
