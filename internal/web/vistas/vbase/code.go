package vbase

import (
	"cmp"
	"context"
	"net/url"
	"strconv"
	"strings"
	"time"

	"jighub/internal/autoria"
	"jighub/internal/blame"
	"jighub/internal/jigd"
	"jighub/internal/md"
	"jighub/internal/ocultos"
	"jighub/internal/textos"
)

// RefInfo dice qué @N se está mirando.
type RefInfo struct {
	Tx    uint64
	Tip   uint64
	AtTip bool // se pidió sin @N: la página sigue a la punta
}

// escPath escapa cada segmento de una ruta para ponerla en una dirección.
func EscPath(p string) string {
	if p == "" {
		return ""
	}
	segs := strings.Split(p, "/")
	for i, s := range segs {
		segs[i] = url.PathEscape(s)
	}
	return strings.Join(segs, "/")
}

// codeLinks arma las direcciones de la experiencia de Código para un proyecto, un tronco y un @N. En la punta de principal las
// direcciones no llevan @N (siguen a la punta); en otro tronco siempre llevan `tronco@N` o `tronco@tip` (code_troncos.go). `Perma`
// siempre lleva el @N.
type CodeLinks struct {
	Base  string
	Trunk string // "" es principal
	Tx    uint64
	AtTip bool
}

// seg es el primer segmento de la dirección: `@N`, `tronco@N`, `tronco@tip`, o vacío en la punta de principal.
func (l CodeLinks) seg() string {
	switch {
	case l.Trunk != "" && l.AtTip:
		return TipSeg(l.Trunk)
	case l.Trunk == "" && l.AtTip:
		return ""
	}
	return RefSeg(l.Trunk, l.Tx)
}

func (l CodeLinks) At() string {
	if s := l.seg(); s != "" {
		return s + "/"
	}
	return ""
}

// Tree es la página de una carpeta.
func (l CodeLinks) Tree(p string) string {
	if p == "" {
		return l.Base + "/arbol/" + l.seg()
	}
	return l.Base + "/arbol/" + l.At() + EscPath(p)
}

// File es la página de un archivo.
func (l CodeLinks) File(p string) string { return l.Base + "/archivo/" + l.At() + EscPath(p) }

// History es la historia de un archivo hasta este @N.
func (l CodeLinks) History(p string) string {
	h := l.Base + "/historia/" + EscPath(p)
	if s := l.seg(); s != "" {
		h += "?hasta=" + s
	}
	return h
}

// PermaFile y PermaTree llevan siempre @N: son los enlaces que se copian.
func (l CodeLinks) PermaFile(p string) string {
	return l.Base + "/archivo/" + RefSeg(l.Trunk, l.Tx) + "/" + EscPath(p)
}

func (l CodeLinks) PermaTree(p string) string {
	return l.Base + "/arbol/" + RefSeg(l.Trunk, l.Tx) + "/" + EscPath(p)
}

// Raw es el contenido crudo de un archivo en el @N exacto.
func (l CodeLinks) Raw(p string) string {
	return l.Base + "/crudo/" + RefSeg(l.Trunk, l.Tx) + "/" + EscPath(p)
}

func TxHref(base string, tx uint64) string { return base + "/cambio/" + strconv.FormatUint(tx, 10) }

// LastChange es el último cambio que tocó una entrada del árbol.
type LastChange struct {
	Tx     uint64
	Agent  string
	Motive string
	At     time.Time
	Aparte string // como en TrunkRow
	// GitAuthor: como en TrunkRow; si está, se enseña en vez de Agent.
	GitAuthor string
}

// isMarkdown dice si la ruta se enseña pintada como markdown.
func IsMarkdown(p string) bool { return md.IsFile(p) }

// FileKind es cómo se muestra un archivo.
type FileKind string

const (
	KindText     FileKind = "texto"
	KindMarkdown FileKind = "markdown"
	KindImage    FileKind = "imagen"
	KindBinary   FileKind = "binario"
	KindHuge     FileKind = "grande"
	KindLink     FileKind = "enlace"
)

// BlameLine es lo que se pinta en la columna de autoría de una línea.
type BlameLine struct {
	Tx     uint64
	Head   bool // primera línea de un bloque del mismo cambio
	Count  int  // líneas del bloque (solo en Head)
	Agent  string
	Motive string
	At     time.Time
	Href   string
	Aparte string // como en TrunkRow
	// GitAuthor: como en TrunkRow; en la columna y en el reparto va en vez de Agent, que es quien subió.
	GitAuthor string
	// Prior es la dirección del archivo en el @N anterior al cambio del bloque (con la línea del bloque); si no hay, NoPrior dice por qué.
	Prior   string
	NoPrior string
	// Skipped es el cambio de solo formato que se saltó para llegar a Tx; 0 si ninguno (code_autoria_formato.go).
	Skipped uint64
	// MovedBy es el cambio que trajo la línea tal cual de MovedFrom (línea MovedLine); 0 si no se movió (code_autoria_movidas.go).
	MovedBy   uint64
	MovedFrom string
	MovedLine int
	// Restored es la reversión que devolvió la línea, y Undid el cambio que deshizo; 0 si no volvió por una reversión.
	Restored, Undid uint64
}

// BlameState dice en qué punto está la autoría de la página.
type BlameState string

const (
	BlameReady   BlameState = "lista"
	BlameWaiting BlameState = "calculando"
	BlameNone    BlameState = "ninguna" // no aplica (binario, enorme, sin índice)
	BlameFailed  BlameState = "error"
)

// FileVM es el dato de la vista de un archivo.
type FileVM struct {
	Page
	// Habla es el contexto de la petición, para las frases que se arman aquí (SetBlame, FillPrior). nil: el idioma de omisión.
	Habla      context.Context
	Ref        RefInfo
	L          CodeLinks
	Path       string
	Name       string
	Parent     string
	Kind       FileKind
	Info       jigd.CatInfo
	Size       int64
	Lang       string
	Lines      []string      // HTML seguro, uno por línea
	Llanas     []string      // en un archivo largo, las mismas líneas sin color; nil: se pinta entero (code_tramos.go)
	TramoQuery string        // lo que la dirección de ahora pide, para pedir sus tramos igual
	Ocultos    ocultos.Found // caracteres que no se ven o reordenan el texto (internal/ocultos); van marcados en Lines
	NLines     int
	Cols       int // columnas de la línea más larga (para el ancho)
	Chunks     int
	Shown      int           // líneas mostradas si el archivo es enorme
	First      int           // líneas que hay antes de la primera mostrada (un archivo por partes)
	Part       int           // ?parte= pedida
	Parts      *PartsVM      // por dónde va quien lee un archivo grande; nil si no va por partes
	Rendered   string        // markdown renderizado
	Encoding   string        // cómo estaba escrito un texto que no es UTF-8 y se muestra convertido (code_codificacion.go)
	LFS        bool          // es un puntero de Git LFS: el contenido no está aquí (code_lfs.go)
	LFSSize    int64         // lo que el puntero dice que pesa
	Index      []HomeHeading // sus encabezados (code_indice.go)
	Waiting    bool          // un .md que sale como código porque el pintor no tuvo sitio: la página lo vuelve a pedir
	Source     bool          // se pidió el código de un markdown
	Target     string        // destino de un enlace simbólico
	TargetHref string        // su dirección, si está dentro del proyecto
	Perma      string
	Copias     CopiasVM // lo que la barra del archivo deja copiar (code_copiar.go)
	// PorqueAbierto: el panel «¿Por qué?» se carga con la página.
	PorqueAbierto bool
	Talks         string      // de dónde se cargan las conversaciones abiertas que enlazan sus líneas (code_hablan.go)
	Author        *LastChange // quién escribió esta versión
	// AuthorPending: el índice de rutas todavía no llega a este @N, así que aún no se sabe quién la escribió.
	AuthorPending bool
	Version       uint64
	Touches       int
	Blame         []BlameLine
	Shares        []autoria.LineShare // cuántas líneas tiene cada agente (con la autoría lista)
	BState        BlameState
	BNote         string
	BPoll         string // dirección que sondea la autoría mientras se calcula
	Tries         int
	Syms          bool        // el lenguaje del archivo se indexa: hay panel de símbolos y nombres clicables
	SymsPending   bool        // al índice de este @N le faltan archivos: algunos nombres aún no son enlaces
	Ambitos       string      // líneas donde empieza cada función o tipo del archivo, para el encabezado fijo (cabecera-fija.js)
	V             VisorVM     // lo que añaden los visores de archivo (code_visores.go)
	Zone          *ZoneNote   // nota de zona protegida (zonas.go); nil si la ruta no está en una
	Owners        *FileOwners // quién lo revisa según CODEOWNERS; nil si nadie
	OwnersIssues  []string    // viendo CODEOWNERS y pudiendo arreglarlo: lo que no hará lo esperado
	Licencia      *LicenciaResumenVM
	PlantillaMal  []string // viendo una plantilla de issue y pudiendo arreglarla: por qué no se usará
	ConfigMal     []string // lo mismo de .editorconfig y de .jighub/ (code_config.go)

	Edit EditAccess // «Editar» y «Eliminar» (code_edicion.go)

	Arbol *ArbolVM // árbol lateral (code_navegacion.go); nil si no se pudo leer la raíz
	// EditorConfig son los `.editorconfig` que valen para el archivo (carpeta → dirección), para quien pinta los tabuladores sin
	// pedir los que no existen. nil: el archivo no tiene tabuladores (code_config.go).
	EditorConfig map[string]string
	Hist         []PriorTouch // toques de esta ruta hasta el @N visto, del más nuevo al más viejo (para la autoría anterior)
	// Analysis son las marcas de los informes de análisis (analisis_page.go); nil si no hay o no se pueden ver.
	Analysis *FileAnalysis
	Formato  formatoVM // los cambios de solo formato que salta la autoría (code_autoria_formato.go)
	Movidas  movidasVM // el código movido que sigue la autoría (code_autoria_movidas.go)
}

const (
	MaxViewBytes  = 1 << 20
	HugeHeadBytes = 256 << 10
	MaxImageBytes = 10 << 20
	ChunkLines    = 100
)

// habla es el contexto en cuyo idioma se arman las frases del archivo.
func (vm *FileVM) habla() context.Context {
	if vm.Habla == nil {
		return context.Background()
	}
	return vm.Habla
}

// waiting deja la página sondeando la autoría; tras unos 30 intentos deja de insistir y lo dice.
func (vm *FileVM) WaitingV() {
	if vm.Tries >= 30 {
		vm.BState, vm.BPoll = BlameFailed, ""
		vm.BNote = textos.CodigoVerAutoriaTarda.T(vm.habla())
		return
	}
	vm.BState, vm.BPoll = BlameWaiting, vm.PollURLV()
}

func (vm *FileVM) PollURLV() string {
	q := url.Values{"parcial": {"1"}, "intento": {strconv.Itoa(vm.Tries + 1)}}
	if vm.Source {
		q.Set("fuente", "1")
	}
	if vm.Formato.Off {
		q.Set("formato", "ver")
	}
	if vm.Movidas.Off {
		q.Set("movidas", "ver")
	}
	return vm.L.File(vm.Path) + "?" + q.Encode()
}

// sameBlock dice si dos líneas van en el mismo bloque de la columna: mismo cambio y, si se saltó uno, el mismo.
func sameBlock(a, b BlameLine) bool {
	return a.Tx == b.Tx && a.Skipped == b.Skipped && a.MovedBy == b.MovedBy && a.MovedFrom == b.MovedFrom && a.Restored == b.Restored
}

// setBlame agrupa líneas consecutivas del mismo cambio (Head y Count), deja la autoría lista en la página y avisa de lo que jig
// recortó o de los renombres por los que pasó el archivo.
func (vm *FileVM) SetBlame(lines []BlameLine, res blame.Result) {
	for i := range lines {
		lines[i].Head = i == 0 || !sameBlock(lines[i-1], lines[i])
	}
	for i := 0; i < len(lines); {
		j := i
		for j < len(lines) && sameBlock(lines[j], lines[i]) {
			j++
		}
		lines[i].Count = j - i
		i = j
	}
	vm.Blame, vm.BState = lines, BlameReady
	byAgent := map[string]int{}
	for _, l := range lines {
		byAgent[cmp.Or(l.GitAuthor, l.Agent)]++
	}
	vm.Shares = autoria.LineShares(byAgent)
	if res.Truncated {
		vm.BNote = textos.CodigoVerHistoriaLarga.T(vm.habla())
	}
	if len(res.RenamedFrom) > 0 {
		names := strings.Join(res.RenamedFrom, textos.CodigoVerEntreComillas.T(vm.habla()))
		vm.BNote = strings.TrimSpace(vm.BNote + " " + textos.CodigoVerRenombres.T(vm.habla(), names))
	}
	vm.FillPrior(res)
}
