package vbase

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"jighub/internal/geojson"
	"jighub/internal/highlight"
	"jighub/internal/idioma"
	"jighub/internal/notebook"
	"jighub/internal/ocultos"
	"jighub/internal/openapi"
	"jighub/internal/textos"
)

const (
	KindTable    FileKind = "tabla"
	KindNotebook FileKind = "cuaderno"
	KindSVG      FileKind = "svg"
	KindJSON     FileKind = "json"
	KindGeo      FileKind = "mapa"
)

// VisorVM es lo que los visores añaden a la vista de un archivo.
type VisorVM struct {
	Alt    bool   // tiene Vista y Código: se muestra el conmutador
	Meta   string // dato corto de la barra («1 234 filas · 5 columnas»)
	Note   string // por qué se muestra el código en vez de la vista
	Pagina int    // ?pagina= pedida (tabla)
	Query  TableQuery
	// Sortable dice que la tabla se puede filtrar y ordenar (la vista de un archivo).
	Sortable bool
	ID       string // id de la vista cuando la página pinta varias; vacío: «vista-codigo»
	Table    *TableVM
	NB       *NBVM
	JSON     *JSONVM
	Geo      *geojson.Map
	Img      *ImgVM
	Media    *MediaVM
	Angle    string // ?angulo= pedido (pieza 3D)
	STL      *STLVM
	Archive  *ArchiveVM
	API      *openapi.Doc
}

// viewID es el id del bloque de la vista, el destino del conmutador Vista | Código.
func (vm FileVM) viewID() string {
	if vm.V.ID != "" {
		return vm.V.ID
	}
	return "vista-codigo"
}

// hasSwitch dice si la barra lleva el conmutador Vista | Código.
func (vm FileVM) HasSwitch() bool {
	return vm.V.Alt || vm.Kind == KindMarkdown || (vm.Kind == KindText && (IsMarkdown(vm.Path) || IsMarkup(vm.Path)))
}

// fall deja el archivo en la vía del código con un aviso que dice por qué no hay vista.
func (vm *FileVM) Fall(format string, a ...any) bool {
	vm.V.Alt = false
	vm.V.Note = fmt.Sprintf(format, a...)
	return false
}

// thousands escribe un entero con espacio duro cada tres cifras («1 234»).
func Thousands(n int) string {
	s := strconv.Itoa(n)
	if n < 0 || len(s) <= 3 {
		return s
	}
	var b strings.Builder
	for i, c := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteString("\u00a0")
		}
		b.WriteRune(c)
	}
	return b.String()
}

// pluralMiles es plural con separador de miles.
func PluralMiles(n int, uno, varios string) string {
	if n == 1 {
		return "1 " + uno
	}
	return Thousands(n) + " " + varios
}

// ThousandsIn es Thousands en el idioma de ctx: «1,234» en inglés y «1 234» en español.
func ThousandsIn(ctx context.Context, n int) string {
	if idioma.Actual(ctx) == idioma.ES {
		return Thousands(n)
	}
	return idioma.Numero(ctx, n)
}

// PluralIn es PluralMiles en el idioma de ctx.
func PluralIn(ctx context.Context, n int, uno, varios idioma.Texto) string {
	word := varios
	if n == 1 {
		word = uno
	}
	return ThousandsIn(ctx, n) + " " + word.T(ctx)
}

// ImgVM es una imagen que se muestra desde /crudo.
type ImgVM struct {
	Src  string
	Alt  string
	W, H int // 0 si no se conocen
}

// JSONVM es el JSON con sangría de 2, resaltado.
type JSONVM struct {
	Lines  []string
	Total  int // líneas del JSON formateado
	Shown  int
	Chunks int
	Cols   int
	Hidden ocultos.Found // en el texto formateado: sus líneas son las que se ven
	Busy   bool          // salió sin colorear porque no había hueco
	Slow   bool          // o porque no dio tiempo
}

// Degraded dice que no se guarde: otra vez puede salir de color.
func (j *JSONVM) Degraded() bool { return j.Busy }

// Lasts es cuánto se puede guardar; 0, sin plazo.
func (j *JSONVM) Lasts() time.Duration { return slowKept(j.Slow) }

func slowKept(slow bool) time.Duration {
	if slow {
		return highlight.SlowKept
	}
	return 0
}

func jsonChunk(j *JSONVM, c int) (int, int) {
	a := c * ChunkLines
	return a, min(a+ChunkLines, len(j.Lines))
}

// TableVM es la página de filas que se muestra.
type TableVM struct {
	Head      []TCell
	Rows      []TRow
	Page      int
	Pages     int
	From, To  int // números de fila de la página (desde 1)
	Total     int
	Prev      string
	Next      string
	Lenient   bool
	Truncated bool
	Sep       string

	// Filtrar y ordenar (code_tabla.go).
	Query  TableQuery
	Action string // a dónde va el formulario del filtro; vacío: sin filtro ni orden
	First  string // la primera página, con el filtro y el orden
	Clear  string // sin filtro
	All    int    // filas del archivo, sin filtrar
}

type TCell struct {
	Text  string
	Title string
	Num   bool
	Empty bool
	Href  string // encabezado: ordenar por esta columna
	Sort  string // encabezado: "ascending" o "descending" si se ordena por ella
}

type TRow struct {
	N     int
	Cells []TCell
}

// NBVM es el notebook ya armado: HTML seguro por celda.
type NBVM struct {
	Cells   []NBCell
	Notice  string
	Version string
	Lang    string
	Code    int
	HasHTML bool // alguna salida era HTML y no se muestra
	Busy    bool // alguna celda salió sin colorear porque no había hueco
	Slow    bool // o porque no dio tiempo
	Cut     bool // se acabó el tiempo del cuaderno, que también gasta la espera de un hueco, y quedó algo sin pintar
}

// Degraded dice que no se guarde: otra vez puede salir de color.
func (n *NBVM) Degraded() bool { return n.Busy }

// cutKept es lo que se guarda lo que quedó a medias por el tiempo de todo el cuaderno: lo justo para no repetirlo en bucle. Lo
// ya pintado lo recuerda el pintor, así que la vez siguiente llega más lejos.
const CutKept = 30 * time.Second

// Lasts es cuánto se puede guardar; 0, sin plazo.
func (n *NBVM) Lasts() time.Duration {
	if n.Cut {
		return CutKept
	}
	return slowKept(n.Slow)
}

type NBCell struct {
	Index   int
	Type    string // markdown | code | raw
	Exec    int
	HTML    string // markdown renderizado
	Lines   string // código resaltado, líneas unidas con \n
	Raw     string
	Outputs []NBOut
}

type NBOut struct {
	Kind   string
	Stream string
	Label  string // «Out [3]»
	Text   string
	Src    string // data: URI validado
	HTML   string // markdown o fórmulas de una salida, ya saneados
	Name   string
	Value  string
	Note   string
	Table  *notebook.Table
}

func execLabel(n int) string {
	if n > 0 {
		return "In [" + strconv.Itoa(n) + "]"
	}
	return "In [ ]"
}

func outLabel(o NBOut) string {
	return o.Label // solo los resultados de la celda llevan «Out [n]»; el resto no lleva rótulo, como en Jupyter
}

func cellKindLabel(ctx context.Context, c NBCell) string {
	switch c.Type {
	case "markdown":
		return textos.CodigoVerCeldaTexto.T(ctx)
	case "code":
		return textos.CodigoVerCeldaCodigo.T(ctx)
	}
	return textos.CodigoVerCeldaCruda.T(ctx)
}

// ocultosText es el aviso de los caracteres que no se ven o cambian el orden de lectura.
func ocultosText(ctx context.Context, f ocultos.Found) string {
	if f.Chars == 1 {
		return textos.CodigoVerOcultoUno.T(ctx)
	}
	return textos.CodigoVerOcultosVarios.T(ctx, ThousandsIn(ctx, f.Chars))
}
