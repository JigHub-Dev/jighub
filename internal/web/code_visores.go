package web

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"github.com/yuin/goldmark/util"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"log/slog"
	"path"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"jighub/internal/geojson"
	"jighub/internal/highlight"
	"jighub/internal/imaging"
	"jighub/internal/md"
	"jighub/internal/notebook"
	"jighub/internal/ocultos"
	"jighub/internal/openapi"
	"jighub/internal/store"
	"jighub/internal/tabular"
)

// Visores de archivo: cada formato con vista propia (tabla, notebook, SVG, JSON, imagen) y su «Vista | Código».
// `fillVisor` lo llama `fillFile` antes de leer el archivo como texto: si devuelve true, la página ya está armada;
// si devuelve false, el archivo sigue por la vía del código (con `vm.V.Note` si hay que decir por qué).

const (
	KindTable    FileKind = "tabla"
	KindNotebook FileKind = "cuaderno"
	KindSVG      FileKind = "svg"
	KindJSON     FileKind = "json"
	KindGeo      FileKind = "mapa"
)

const (
	maxNotebookBytes = 8 << 20 // un notebook con gráficos pesa mucho más que 1 MiB
	tableRowsPerPage = 1000
	maxPageCells     = 50_000    // filas × columnas de una página de tabla: con muchas columnas entran menos filas
	imageHeadBytes   = 512 << 10 // la cabecera de un JPEG con EXIF cabe de sobra
	svgHeadBytes     = 32 << 10
	jsonMaxLines     = 10000
	cellMaxRunes     = 300 // lo que se manda al navegador de una celda de tabla
	cellTitleRunes   = 1000
)

// VisorVM es lo que los visores añaden a la vista de un archivo.
type VisorVM struct {
	Alt    bool   // tiene Vista y Código: se muestra el conmutador
	Meta   string // dato corto de la barra («1 234 filas · 5 columnas»)
	Note   string // por qué se muestra el código en vez de la vista
	Pagina int    // ?pagina= pedida (tabla)
	Query  tableQuery
	// Sortable dice que la tabla se puede filtrar y ordenar (la vista de un archivo o de un fragmento).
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
func (vm FileVM) hasSwitch() bool {
	return vm.V.Alt || vm.Kind == KindMarkdown || (vm.Kind == KindText && (isMarkdown(vm.Path) || isMarkup(vm.Path)))
}

// ---------- entrada ----------

func (s *Server) fillVisor(ctx context.Context, vm *FileVM, p store.Project, rel string) bool {
	ext := strings.ToLower(path.Ext(rel))
	if _, isImg := imageExt[ext]; isImg {
		if vm.Info.Size > maxImageBytes {
			return false
		}
		if ext == ".svg" {
			return s.visorSVG(ctx, vm, p, rel)
		}
		s.visorImage(ctx, vm, p, rel)
		return true
	}
	if openapi.Name(rel) {
		if vm.Source {
			vm.V.Alt = vm.Info.Size <= openapi.MaxBytes
			return false
		}
		if s.visorAPI(ctx, vm, p, rel) { // si no lo es, sigue como cualquier JSON o YAML
			return true
		}
	}
	switch ext {
	case ".csv", ".tsv":
		return s.visorTable(ctx, vm, p, rel, ext)
	case ".ipynb":
		return s.visorNotebook(ctx, vm, p, rel)
	case ".json":
		return s.visorJSON(ctx, vm, p, rel)
	case ".geojson", ".topojson":
		return s.visorGeo(ctx, vm, p, rel)
	case ".stl":
		return s.visorSTL(ctx, vm, p, rel)
	case ".pdf":
		return s.visorPDF(ctx, vm, p, rel)
	case ".mmd", ".mermaid":
		return s.visorDiagram(ctx, vm, p, rel)
	}
	if format := archiveFormat(rel); format != "" {
		return s.visorArchive(ctx, vm, p, rel, format)
	}
	return s.visorMedia(ctx, vm, p, rel)
}

// fall deja el archivo en la vía del código con un aviso que dice por qué no hay vista.
func (vm *FileVM) fall(format string, a ...any) bool {
	vm.V.Alt = false
	vm.V.Note = fmt.Sprintf(format, a...)
	return false
}

// thousands escribe un entero con espacio duro cada tres cifras («1 234»).
func thousands(n int) string {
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
func pluralMiles(n int, uno, varios string) string {
	if n == 1 {
		return "1 " + uno
	}
	return thousands(n) + " " + varios
}

// ---------- imágenes ----------

// ImgVM es una imagen que se muestra desde /crudo.
type ImgVM struct {
	Src  string
	Alt  string
	W, H int // 0 si no se conocen
}

func (s *Server) visorImage(ctx context.Context, vm *FileVM, p store.Project, rel string) {
	vm.Kind, vm.BState = KindImage, BlameNone
	vm.V.Img = &ImgVM{Src: vm.L.Raw(rel), Alt: "Vista de " + vm.Name}
	if head, _, err := s.jd.ReadHead(ctx, p.JigdProject, vm.Ref.Tx, rel, imageHeadBytes); err == nil {
		if cfg, format, err := imageSize(head); err == nil && cfg.Width > 0 && cfg.Height > 0 {
			vm.V.Img.W, vm.V.Img.H = cfg.Width, cfg.Height
			vm.V.Meta = fmt.Sprintf("%s · %s × %s px · %s", strings.ToUpper(format), thousands(cfg.Width), thousands(cfg.Height), humanSize(vm.Size))
		}
	}
	if vm.V.Meta == "" {
		vm.V.Meta = humanSize(vm.Size)
	}
	s.fillAuthor(ctx, vm, p)
}

// ---------- SVG ----------

func (s *Server) visorSVG(ctx context.Context, vm *FileVM, p store.Project, rel string) bool {
	if vm.Source {
		vm.V.Alt = vm.Info.Size <= maxViewBytes
		return false
	}
	head, _, err := s.jd.ReadHead(ctx, p.JigdProject, vm.Ref.Tx, rel, svgHeadBytes)
	if err != nil {
		return vm.fall("No se pudo leer el SVG. Se muestra el código.")
	}
	box, w, h, ok := svgSize(head)
	if !ok {
		return vm.fall("El archivo no tiene un elemento <svg> legible, así que no se puede mostrar como imagen. Se muestra el código.")
	}
	vm.Kind, vm.BState = KindSVG, BlameNone
	vm.V.Alt = vm.Info.Size <= maxViewBytes
	vm.V.Img = &ImgVM{Src: vm.L.Raw(rel), Alt: "Vista de " + vm.Name, W: w, H: h}
	parts := []string{"SVG"}
	if box != "" {
		parts = append(parts, "viewBox "+box)
	} else {
		parts = append(parts, "sin viewBox")
	}
	if w > 0 && h > 0 {
		parts = append(parts, fmt.Sprintf("%s × %s", thousands(w), thousands(h)))
	}
	parts = append(parts, humanSize(vm.Size))
	vm.V.Meta = strings.Join(parts, " · ")
	s.fillAuthor(ctx, vm, p)
	return true
}

// svgSize lee el elemento raíz: devuelve el viewBox tal cual, y el ancho y alto en píxeles (de width/height o, si no hay, del viewBox).
// ok es false si no hay un <svg> al principio.
func svgSize(head []byte) (viewBox string, w, h int, ok bool) {
	dec := xml.NewDecoder(bytes.NewReader(head))
	dec.Strict = false
	dec.CharsetReader = func(_ string, in io.Reader) (io.Reader, error) { return in, nil }
	for {
		tok, err := dec.Token()
		if err != nil {
			return "", 0, 0, false
		}
		se, isStart := tok.(xml.StartElement)
		if !isStart {
			continue
		}
		if !strings.EqualFold(se.Name.Local, "svg") {
			return "", 0, 0, false
		}
		var aw, ah string
		for _, a := range se.Attr {
			switch strings.ToLower(a.Name.Local) {
			case "viewbox":
				viewBox = strings.Join(strings.FieldsFunc(a.Value, func(r rune) bool { return r == ' ' || r == ',' || r == '\t' || r == '\n' }), " ")
			case "width":
				aw = a.Value
			case "height":
				ah = a.Value
			}
		}
		w, h = svgLength(aw), svgLength(ah)
		if f := strings.Fields(viewBox); len(f) == 4 && (w == 0 || h == 0) {
			vw, e1 := strconv.ParseFloat(f[2], 64)
			vh, e2 := strconv.ParseFloat(f[3], 64)
			if e1 == nil && e2 == nil && vw > 0 && vh > 0 {
				w, h = int(vw+.5), int(vh+.5)
			}
		}
		return viewBox, w, h, true
	}
}

// svgLength lee «24», «24px» o «24.5»; las unidades relativas (%, em) no dicen un tamaño y dan 0.
func svgLength(s string) int {
	s = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(s), "px"))
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || v <= 0 || v > 100000 {
		return 0
	}
	return int(v + .5)
}

// ---------- JSON ----------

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

func (s *Server) visorJSON(ctx context.Context, vm *FileVM, p store.Project, rel string) bool {
	if vm.Source {
		vm.V.Alt = vm.Info.Size <= maxViewBytes
		return false
	}
	if vm.Info.Size > maxViewBytes {
		return vm.fall("El archivo pesa %s: es demasiado grande para la vista formateada. Se muestran las primeras líneas del código.", humanSize(vm.Size))
	}
	key := "json:" + jigKey(p) + ":" + vm.Info.Hash
	v, err := memo(s.cache, key, forever, func() (*JSONVM, error) {
		data, _, err := s.jd.ReadFile(ctx, p.JigdProject, vm.Ref.Tx, rel, maxViewBytes)
		if err != nil {
			return nil, err
		}
		return buildJSON(ctx, rel, data)
	})
	if err != nil {
		return vm.fall("%s Se muestra el código.", jsonProblem(err))
	}
	vm.Kind, vm.BState = KindJSON, BlameNone
	vm.V.Alt = true
	vm.V.JSON = v
	vm.V.Meta = pluralMiles(v.Total, "línea formateada", "líneas formateadas") + ", sangría de 2"
	s.fillAuthor(ctx, vm, p)
	return true
}

func jsonProblem(err error) string {
	var pe *visorError
	if errors.As(err, &pe) {
		return pe.Error()
	}
	slog.Warn("visor: no se pudo leer el archivo", "error", err)
	return "No pudimos leer el archivo. Recarga en un momento."
}

type visorError struct{ msg string }

func (e *visorError) Error() string { return e.msg }

func buildJSON(ctx context.Context, rel string, data []byte) (*JSONVM, error) {
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, &visorError{"El archivo está vacío, y un JSON vacío no es válido."}
	}
	var doc any
	if err := json.Unmarshal(data, &doc); err != nil {
		var se *json.SyntaxError
		if errors.As(err, &se) {
			line, col := lineCol(data, se.Offset)
			return nil, &visorError{fmt.Sprintf("JSON inválido en la línea %d, columna %d: %s.", line, col, syntaxProblem(data, se))}
		}
		return nil, &visorError{"JSON inválido: " + err.Error() + "."}
	}
	if indentedSize(data) > maxIndented {
		return nil, &visorError{"El JSON está demasiado anidado para la vista formateada."}
	}
	var buf bytes.Buffer
	if err := json.Indent(&buf, data, "", "  "); err != nil {
		return nil, &visorError{"JSON inválido: " + err.Error() + "."}
	}
	hl := highlight.Lines(ctx, path.Base(rel), buf.Bytes())
	out := &JSONVM{Busy: hl.Busy, Slow: hl.Slow, Lines: ocultos.MarkLines(hl.Lines), Total: len(hl.Lines), Cols: maxCols(buf.Bytes()),
		Hidden: ocultos.Find(buf.Bytes())}
	if len(out.Lines) > jsonMaxLines {
		out.Lines = out.Lines[:jsonMaxLines]
	}
	out.Shown = len(out.Lines)
	out.Chunks = (out.Shown + chunkLines - 1) / chunkLines
	return out, nil
}

// maxIndented es el tope del JSON ya sangrado.
const maxIndented = 4 << 20

// indentedSize estima por arriba lo que ocupará un JSON válido con sangría de 2: cada línea nueva lleva el doble de espacios que
// su profundidad, así que 1 MiB muy anidado se convertía en gigabytes.
func indentedSize(data []byte) int {
	size, depth, inString := len(data), 0, false
	for i := 0; i < len(data) && size <= maxIndented; i++ {
		c := data[i]
		if inString {
			switch c {
			case '\\':
				i++
			case '"':
				inString = false
			}
			continue
		}
		switch c {
		case '"':
			inString = true
		case '{', '[':
			depth++
			size += 2*depth + 1
		case '}', ']':
			depth--
			size += 2*depth + 1
		case ',':
			size += 2*depth + 1
		}
	}
	return size
}

// syntaxProblem dice en español qué encontró el lector de JSON (los mensajes de encoding/json vienen en inglés).
func syntaxProblem(data []byte, se *json.SyntaxError) string {
	if strings.Contains(se.Error(), "end of JSON input") || se.Offset > int64(len(data)) {
		return "el archivo termina antes de cerrar el JSON"
	}
	r, _ := utf8.DecodeLastRune(data[:max(se.Offset, 1)])
	return fmt.Sprintf("carácter inesperado «%c»", r)
}

// lineCol traduce el desplazamiento de un error de sintaxis a línea y columna (desde 1).
func lineCol(data []byte, off int64) (int, int) {
	off = min(max(off, 1), int64(len(data)))
	head := data[:off]
	line := bytes.Count(head, []byte("\n")) + 1
	col := utf8.RuneCount(head[bytes.LastIndexByte(head, '\n')+1:])
	return line, max(col, 1)
}

func jsonChunk(j *JSONVM, c int) (int, int) {
	a := c * chunkLines
	return a, min(a+chunkLines, len(j.Lines))
}

// ---------- tablas (CSV, TSV) ----------

// tableData es un CSV ya leído; se guarda por contenido.
type tableData struct {
	T         *tabular.Table
	Truncated bool // el archivo pasaba de 1 MiB y solo se leyó el principio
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
	Query  tableQuery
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

func (s *Server) visorTable(ctx context.Context, vm *FileVM, p store.Project, rel, ext string) bool {
	if vm.Source {
		vm.V.Alt = true
		return false
	}
	key := "tabla:" + jigKey(p) + ":" + vm.Info.Hash + ":" + ext
	td, err := memo(s.cache, key, forever, func() (*tableData, error) {
		var data []byte
		var err error
		truncated := vm.Info.Size > maxViewBytes
		if truncated {
			data, _, err = s.jd.ReadHead(ctx, p.JigdProject, vm.Ref.Tx, rel, maxViewBytes)
			if i := bytes.LastIndexByte(data, '\n'); i > 0 {
				data = data[:i]
			}
		} else {
			data, _, err = s.jd.ReadFile(ctx, p.JigdProject, vm.Ref.Tx, rel, maxViewBytes)
		}
		if err != nil {
			return nil, err
		}
		var sep rune
		if ext == ".tsv" {
			sep = '\t'
		}
		t, err := tabular.Parse(data, sep)
		if err != nil {
			return nil, err
		}
		return &tableData{T: t, Truncated: truncated}, nil
	})
	if err != nil {
		if errors.Is(err, tabular.ErrFormat) {
			vm.V.Alt = false
			return false // no es texto: la página dice que es binario
		}
		return vm.fall("No se pudo leer como tabla: %s Se muestra el código.", capitalizeEnd(err.Error()))
	}
	vm.Kind, vm.BState = KindTable, BlameNone
	vm.V.Alt = true
	vm.V.Sortable = true
	vm.V.Table = tablePage(vm, td, vm.V.Pagina)
	t := td.T
	vm.V.Meta = fmt.Sprintf("%s · %s · separador: %s", pluralMiles(len(t.Rows), "fila", "filas"), pluralMiles(t.Cols, "columna", "columnas"), tabular.SepName(t.Sep))
	s.fillAuthor(ctx, vm, p)
	return true
}

func capitalizeEnd(s string) string {
	s = strings.TrimSpace(s)
	if s != "" && !strings.HasSuffix(s, ".") {
		s += "."
	}
	return s
}

func tablePage(vm *FileVM, td *tableData, page int) *TableVM {
	t := td.T
	q := vm.V.Query
	sortable := vm.V.Sortable
	if !sortable {
		q = tableQuery{}
	}
	if q.Col > t.Cols {
		q.Col, q.Desc = 0, false
	}
	if q.In > t.Cols {
		q.In = 0
	}
	var order []int // nil: todas las filas en el orden del archivo
	total := len(t.Rows)
	if q.Filter != "" || q.Col > 0 {
		order = t.SelectIn(q.Filter, q.In, q.Col, q.Desc)
		total = len(order)
	}
	perPage := max(1, min(tableRowsPerPage, maxPageCells/max(t.Cols, 1)))
	pages := max(1, (total+perPage-1)/perPage)
	page = min(max(page, 1), pages)
	from := (page - 1) * perPage
	to := min(from+perPage, total)
	tv := &TableVM{Page: page, Pages: pages, Total: total, Lenient: t.Lenient, Truncated: td.Truncated, Sep: tabular.SepName(t.Sep), Query: q, All: len(t.Rows)}
	if total > 0 {
		tv.From, tv.To = from+1, to
	}
	for i, h := range t.Header {
		c := cell(h, false)
		if c.Empty {
			c.Text, c.Empty = "Columna "+strconv.Itoa(i+1), true
		}
		c.Num = t.Numeric[i]
		if sortable {
			c.Href, c.Sort = q.header(vm.L.File(vm.Path), i+1)
		}
		tv.Head = append(tv.Head, c)
	}
	for n := from; n < to; n++ {
		r := n
		if order != nil {
			r = order[n]
		}
		row := TRow{N: r + 1, Cells: make([]TCell, 0, t.Cols)}
		for i := range t.Cols {
			v := "" // una fila corta se completa aquí, solo para lo que se pinta
			if i < len(t.Rows[r]) {
				v = t.Rows[r][i]
			}
			row.Cells = append(row.Cells, cell(v, t.Numeric[i]))
		}
		tv.Rows = append(tv.Rows, row)
	}
	base := vm.L.File(vm.Path)
	if sortable {
		tv.Action, tv.Clear = base, base+tableQuery{Col: q.Col, Desc: q.Desc}.encode(1)
	}
	tv.First = base + q.encode(1)
	if page > 1 {
		tv.Prev = base + q.encode(page-1)
	}
	if page < pages {
		tv.Next = base + q.encode(page+1)
	}
	return tv
}

// cell prepara una celda: recorta las muy largas y deja el texto completo (con tope) en el título.
func cell(v string, num bool) TCell {
	c := TCell{Text: v, Num: num, Empty: strings.TrimSpace(v) == ""}
	if head, cut := firstRunes(v, cellMaxRunes); cut {
		c.Text = head + "…"
	}
	if _, long := firstRunes(v, 40); long || strings.ContainsAny(v, "\n\r") {
		c.Title = v
		if head, cut := firstRunes(v, cellTitleRunes); cut {
			c.Title = head + "…"
		}
	}
	return c
}

// firstRunes devuelve los primeros n caracteres de s, sin copiarlo, y si quedó algo fuera.
func firstRunes(s string, n int) (string, bool) {
	for i := range s {
		if n == 0 {
			return s[:i], true
		}
		n--
	}
	return s, false
}

// ---------- notebooks ----------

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
}

// Degraded dice que no se guarde: otra vez puede salir de color.
func (n *NBVM) Degraded() bool { return n.Busy }

// Lasts es cuánto se puede guardar; 0, sin plazo.
func (n *NBVM) Lasts() time.Duration { return slowKept(n.Slow) }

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

func (s *Server) visorNotebook(ctx context.Context, vm *FileVM, p store.Project, rel string) bool {
	if vm.Source {
		vm.V.Alt = true
		return false
	}
	if vm.Info.Size > maxNotebookBytes {
		return vm.fall("El notebook pesa %s: es demasiado grande para la vista (el tope es %s). Se muestran las primeras líneas del código.", humanSize(vm.Size), humanSize(maxNotebookBytes))
	}
	tx := vm.Ref.Tx
	l := vm.L
	key := fmt.Sprintf("cuaderno:%s:%s:%d:%s", scopeKey(ctx, p), vm.Info.Hash, tx, rel)
	nb, err := memo(s.cache, key, forever, func() (*NBVM, error) {
		data, _, err := s.jd.ReadFile(ctx, p.JigdProject, tx, rel, maxNotebookBytes)
		if err != nil {
			return nil, err
		}
		parsed, err := notebook.Parse(data)
		if err != nil {
			return nil, &visorError{err.Error()}
		}
		dir := path.Dir(rel)
		if dir == "." {
			dir = ""
		}
		return buildNotebook(ctx, parsed, md.Options{
			Dir:      dir,
			FileBase: l.fileBase(tx),
			RawBase:  l.rawBase(tx),
		}), nil
	})
	if err != nil {
		var je *visorError
		if errors.As(err, &je) {
			return vm.fall("No se pudo leer como notebook: %s Se muestra el código.", capitalizeEnd(je.msg))
		}
		return vm.fall("No se pudo leer el notebook: %s Se muestra el código.", capitalizeEnd(err.Error()))
	}
	vm.Kind, vm.BState = KindNotebook, BlameNone
	vm.V.Alt = true
	vm.V.NB = nb
	meta := pluralMiles(len(nb.Cells), "celda", "celdas")
	if nb.Lang != "" {
		meta += " · " + nb.Lang
	}
	meta += " · nbformat " + nb.Version
	vm.V.Meta = meta
	s.fillAuthor(ctx, vm, p)
	return true
}

func buildNotebook(ctx context.Context, nb *notebook.Notebook, mo md.Options) *NBVM {
	out := &NBVM{Version: nb.Version, Lang: nb.Lang}
	if nb.Total > len(nb.Cells) {
		out.Notice = fmt.Sprintf("Se muestran las primeras %d de %s celdas. El resto está en la vista Código.", len(nb.Cells), thousands(nb.Total))
	}
	// El resaltado tiene tope por celda y, además, para el cuaderno entero; las imágenes pegadas, un tope de lo que ocupan
	// repetidas (cada referencia copia la imagen entera en la página).
	mo.Ctx = ctx
	var spent, spentText time.Duration
	budget := maxAttachmentHTML
	written := 0 // HTML de las celdas de texto ya pintadas
	left := maxNotebookHTML
	full := false // no cabe más: se corta aquí
	for i, c := range nb.Cells {
		// Antes de pintar o partir en líneas: lo que la celda trae ya no cabe.
		if len(c.Source)+nbLineCost*strings.Count(c.Source, "\n") > left {
			full = true
			break
		}
		nc := NBCell{Index: i + 1, Type: c.Type, Exec: c.Exec}
		switch c.Type {
		case "markdown":
			// Pasado el tope del cuaderno, las que quedan salen como texto y ni se pintan.
			if written >= maxNotebookMarkdownHTML || spentText >= maxNotebookHighlight {
				nc.Type, nc.Raw = "raw", c.Source
				break
			}
			start := time.Now()
			html, err := md.RenderWith([]byte(c.Source), mo)
			spentText += time.Since(start)
			written += len(html)
			out.Busy = out.Busy || errors.Is(err, md.ErrBusy) // no se guarda: otra vez puede pintarse
			if err != nil {
				nc.Type, nc.Raw = "raw", c.Source
			} else {
				var omitted bool
				if nc.HTML, omitted = attach(html, c.Attachments, &budget); omitted {
					out.Notice = strings.TrimSpace(out.Notice + " Algunas imágenes pegadas se repiten demasiado y no se muestran.")
				}
			}
		case "code":
			out.Code++
			lang := nb.Lang
			if spent >= maxNotebookHighlight {
				lang, out.Slow = "", true
			}
			start := time.Now()
			hl := highlight.LinesLang(ctx, lang, []byte(c.Source))
			out.Busy, out.Slow = out.Busy || hl.Busy, out.Slow || hl.Slow
			spent += time.Since(start)
			nc.Lines = strings.Join(hl.Lines, "\n")
		default:
			nc.Type, nc.Raw = "raw", c.Source
		}
		size := nbBlockCost + len(nc.HTML) + len(nc.Lines) + escapedLen(nc.Raw)
		if size > left {
			full = true
			break
		}
		left -= size
		for _, o := range c.Outputs {
			// El markdown y las fórmulas de una salida se pintan con los topes de las celdas de texto; si no, salen como texto.
			rich := ""
			if o.Rich == "markdown" && written < maxNotebookMarkdownHTML && spentText < maxNotebookHighlight {
				start := time.Now()
				html, err := md.RenderWith([]byte(o.Text), mo)
				spentText += time.Since(start)
				written += len(html)
				out.Busy = out.Busy || errors.Is(err, md.ErrBusy)
				if err == nil {
					rich = html
				}
			}
			// Se mide antes de armar la salida: el data: URI de una imagen es otra copia entera.
			size := nbBlockCost + escapedLen(o.Text) + escapedLen(o.Name) + escapedLen(o.Value) + escapedLen(o.Note)
			if rich != "" {
				size = nbBlockCost + len(rich) + escapedLen(o.Note)
			}
			if o.Kind == notebook.OutImage {
				size += len(o.B64)
			}
			if o.Table != nil {
				for _, row := range o.Table.Rows {
					for _, c := range row {
						size += nbCellCost + escapedLen(c.Text)
					}
				}
			}
			if size > left {
				full = true
				break
			}
			left -= size
			no := NBOut{Kind: o.Kind, Stream: o.Stream, Text: o.Text, Name: o.Name, Value: o.Value, Note: o.Note, Table: o.Table}
			if o.Table != nil && o.Table.Cut {
				no.Note = strings.TrimSpace(no.Note + " Tabla recortada.")
			}
			if o.Exec > 0 {
				no.Label = "Out [" + strconv.Itoa(o.Exec) + "]"
			}
			if o.Kind == notebook.OutImage {
				no.Src = o.DataURI()
			}
			if rich != "" {
				no.Kind, no.HTML, no.Text = "rico", rich, ""
			}
			if o.Kind == notebook.OutHTML {
				out.HasHTML = true
			}
			nc.Outputs = append(nc.Outputs, no)
		}
		if c.MoreOutputs > 0 && !full {
			nc.Outputs = append(nc.Outputs, NBOut{Kind: notebook.OutOmit, Note: "Esta celda trae " + pluralMiles(c.MoreOutputs, "salida más, que no se muestra.", "salidas más, que no se muestran.")})
		}
		out.Cells = append(out.Cells, nc)
		if full {
			break
		}
	}
	if full {
		out.Notice = strings.TrimSpace(out.Notice + " El notebook es demasiado grande para verlo entero: la vista se corta antes del final. El resto está en la vista Código.")
	}
	return out
}

// escapedLen es lo que ocupa s ya escapado en la página.
func escapedLen(s string) int {
	n := len(s)
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '<', '>':
			n += 3
		case '&', '\'', '"':
			n += 4
		}
	}
	return n
}

const (
	maxNotebookHighlight = 3 * time.Second
	// maxNotebookMarkdownHTML es lo que suman, como mucho, las celdas de texto de un cuaderno (más la última que entre).
	maxNotebookMarkdownHTML = 8 << 20
	maxAttachmentHTML       = 12 << 20
	maxCellAttachments      = 50
	// maxNotebookHTML es lo que suma todo lo que sale de todas las celdas y sus salidas (la entrada la topa maxNotebookBytes).
	maxNotebookHTML = 24 << 20
	nbBlockCost     = 512 // marcado que la página añade a cada celda y a cada salida
	nbLineCost      = 16  // memoria de cada línea de una celda al partirla
	nbCellCost      = 64  // marcado de cada celda de una tabla de salida
)

// attach pone en el HTML de una celda las imágenes pegadas (`attachment:nombre`), sin pasar de budget bytes en todo el
// cuaderno. omitted dice que alguna se quedó sin poner.
func attach(out string, attachments map[string]string, budget *int) (string, bool) {
	omitted, n := false, 0
	for name, uri := range attachments {
		if n++; n > maxCellAttachments {
			return out, true
		}
		// Como lo escribe el renderizador de goldmark.
		ref := `"` + string(util.EscapeHTML(util.URLEscape([]byte("attachment:"+name), true))) + `"`
		times := strings.Count(out, ref)
		if times == 0 {
			continue
		}
		if times > *budget/(len(uri)+2) {
			omitted = true
			continue
		}
		*budget -= times * (len(uri) + 2)
		out = strings.ReplaceAll(out, ref, `"`+uri+`"`)
	}
	return out, omitted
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

func cellKindLabel(c NBCell) string {
	switch c.Type {
	case "markdown":
		return "texto"
	case "code":
		return "código"
	}
	return "cruda"
}

// imageSize lee las medidas de la cabecera; de GIF y WebP sin su decodificador.
func imageSize(head []byte) (image.Config, string, error) {
	if w, h, format, ok := imaging.HeaderSize(head); ok {
		return image.Config{Width: w, Height: h}, format, nil
	}
	return image.DecodeConfig(bytes.NewReader(head))
}

// ocultosText es el aviso de los caracteres que no se ven o cambian el orden de lectura.
func ocultosText(f ocultos.Found) string {
	if f.Chars == 1 {
		return "1 carácter de este archivo no se ve o cambia el orden en que se lee. Va marcado con su código."
	}
	return thousands(f.Chars) + " caracteres de este archivo no se ven o cambian el orden en que se lee. Van marcados con su código."
}
