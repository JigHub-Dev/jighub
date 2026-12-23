package web

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"log/slog"
	"path"
	"strconv"
	"strings"
	"unicode/utf8"

	"jighub/internal/highlight"
	"jighub/internal/imaging"
	"jighub/internal/md"
	"jighub/internal/notebook"
	"jighub/internal/ocultos"
	"jighub/internal/openapi"
	"jighub/internal/store"
	"jighub/internal/tabular"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
)

// Visores de archivo: cada formato con vista propia (tabla, notebook, SVG, JSON, imagen) y su «Vista | Código».
// `fillVisor` lo llama `fillFile` antes de leer el archivo como texto: si devuelve true, la página ya está armada;
// si devuelve false, el archivo sigue por la vía del código (con `vm.V.Note` si hay que decir por qué).

// ---------- entrada ----------

func (s *Server) fillVisor(ctx context.Context, vm *vbase.FileVM, p store.Project, rel string) bool {
	ext := strings.ToLower(path.Ext(rel))
	if _, isImg := imageExt[ext]; isImg {
		if vm.Info.Size > vbase.MaxImageBytes {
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
	if format := vcodigo.ArchiveFormat(rel); format != "" {
		return s.visorArchive(ctx, vm, p, rel, format)
	}
	return s.visorMedia(ctx, vm, p, rel)
}

// ---------- imágenes ----------

func (s *Server) visorImage(ctx context.Context, vm *vbase.FileVM, p store.Project, rel string) {
	vm.Kind, vm.BState = vbase.KindImage, vbase.BlameNone
	vm.V.Img = &vbase.ImgVM{Src: vm.L.Raw(rel), Alt: "Vista de " + vm.Name}
	if head, _, err := s.jd.ReadHead(ctx, p.JigdProject, vm.Ref.Tx, rel, vcodigo.ImageHeadBytes); err == nil {
		if cfg, format, err := imageSize(head); err == nil && cfg.Width > 0 && cfg.Height > 0 {
			vm.V.Img.W, vm.V.Img.H = cfg.Width, cfg.Height
			vm.V.Meta = fmt.Sprintf("%s · %s × %s px · %s", strings.ToUpper(format), vbase.Thousands(cfg.Width), vbase.Thousands(cfg.Height), vbase.HumanSize(vm.Size))
		}
	}
	if vm.V.Meta == "" {
		vm.V.Meta = vbase.HumanSize(vm.Size)
	}
	s.fillAuthor(ctx, vm, p)
}

// ---------- SVG ----------

func (s *Server) visorSVG(ctx context.Context, vm *vbase.FileVM, p store.Project, rel string) bool {
	if vm.Source {
		vm.V.Alt = vm.Info.Size <= vbase.MaxViewBytes
		return false
	}
	head, _, err := s.jd.ReadHead(ctx, p.JigdProject, vm.Ref.Tx, rel, vcodigo.SvgHeadBytes)
	if err != nil {
		return vm.Fall("No se pudo leer el SVG. Se muestra el código.")
	}
	box, w, h, ok := svgSize(head)
	if !ok {
		return vm.Fall("El archivo no tiene un elemento <svg> legible, así que no se puede mostrar como imagen. Se muestra el código.")
	}
	vm.Kind, vm.BState = vbase.KindSVG, vbase.BlameNone
	vm.V.Alt = vm.Info.Size <= vbase.MaxViewBytes
	vm.V.Img = &vbase.ImgVM{Src: vm.L.Raw(rel), Alt: "Vista de " + vm.Name, W: w, H: h}
	parts := []string{"SVG"}
	if box != "" {
		parts = append(parts, "viewBox "+box)
	} else {
		parts = append(parts, "sin viewBox")
	}
	if w > 0 && h > 0 {
		parts = append(parts, fmt.Sprintf("%s × %s", vbase.Thousands(w), vbase.Thousands(h)))
	}
	parts = append(parts, vbase.HumanSize(vm.Size))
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

func (s *Server) visorJSON(ctx context.Context, vm *vbase.FileVM, p store.Project, rel string) bool {
	if vm.Source {
		vm.V.Alt = vm.Info.Size <= vbase.MaxViewBytes
		return false
	}
	if vm.Info.Size > vbase.MaxViewBytes {
		return vm.Fall("El archivo pesa %s: es demasiado grande para la vista formateada. Se muestran las primeras líneas del código.", vbase.HumanSize(vm.Size))
	}
	key := "json:" + s.llave(ctx, p) + ":" + vm.Info.Hash
	v, err := memo(s.cache, key, forever, func() (*vbase.JSONVM, error) {
		data, _, err := s.jd.ReadFile(ctx, p.JigdProject, vm.Ref.Tx, rel, vbase.MaxViewBytes)
		if err != nil {
			return nil, err
		}
		return buildJSON(ctx, rel, data)
	})
	if err != nil {
		return vm.Fall("%s Se muestra el código.", jsonProblem(err))
	}
	vm.Kind, vm.BState = vbase.KindJSON, vbase.BlameNone
	vm.V.Alt = true
	vm.V.JSON = v
	vm.V.Meta = vbase.PluralMiles(v.Total, "línea formateada", "líneas formateadas") + ", sangría de 2"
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

func buildJSON(ctx context.Context, rel string, data []byte) (*vbase.JSONVM, error) {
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
	out := &vbase.JSONVM{Busy: hl.Busy, Slow: hl.Slow, Lines: ocultos.MarkLines(hl.Lines), Total: len(hl.Lines), Cols: maxCols(buf.Bytes()),
		Hidden: ocultos.Find(buf.Bytes())}
	if len(out.Lines) > vcodigo.JsonMaxLines {
		out.Lines = out.Lines[:vcodigo.JsonMaxLines]
	}
	out.Shown = len(out.Lines)
	out.Chunks = (out.Shown + vbase.ChunkLines - 1) / vbase.ChunkLines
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

// ---------- tablas (CSV, TSV) ----------

func (s *Server) visorTable(ctx context.Context, vm *vbase.FileVM, p store.Project, rel, ext string) bool {
	if vm.Source {
		vm.V.Alt = true
		return false
	}
	key := "tabla:" + s.llave(ctx, p) + ":" + vm.Info.Hash + ":" + ext
	td, err := memo(s.cache, key, forever, func() (*vcodigo.TableData, error) {
		var data []byte
		var err error
		truncated := vm.Info.Size > vbase.MaxViewBytes
		if truncated {
			data, _, err = s.jd.ReadHead(ctx, p.JigdProject, vm.Ref.Tx, rel, vbase.MaxViewBytes)
			if i := bytes.LastIndexByte(data, '\n'); i > 0 {
				data = data[:i]
			}
		} else {
			data, _, err = s.jd.ReadFile(ctx, p.JigdProject, vm.Ref.Tx, rel, vbase.MaxViewBytes)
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
		return &vcodigo.TableData{T: t, Truncated: truncated}, nil
	})
	if err != nil {
		if errors.Is(err, tabular.ErrFormat) {
			vm.V.Alt = false
			return false // no es texto: la página dice que es binario
		}
		return vm.Fall("No se pudo leer como tabla: %s Se muestra el código.", vcodigo.CapitalizeEnd(err.Error()))
	}
	vm.Kind, vm.BState = vbase.KindTable, vbase.BlameNone
	vm.V.Alt = true
	vm.V.Sortable = true
	vm.V.Table = vcodigo.TablePage(vm, td, vm.V.Pagina)
	t := td.T
	vm.V.Meta = fmt.Sprintf("%s · %s · separador: %s", vbase.PluralMiles(len(t.Rows), "fila", "filas"), vbase.PluralMiles(t.Cols, "columna", "columnas"), tabular.SepName(t.Sep))
	s.fillAuthor(ctx, vm, p)
	return true
}

// ---------- notebooks ----------

func (s *Server) visorNotebook(ctx context.Context, vm *vbase.FileVM, p store.Project, rel string) bool {
	if vm.Source {
		vm.V.Alt = true
		return false
	}
	if vm.Info.Size > vcodigo.MaxNotebookBytes {
		return vm.Fall("El notebook pesa %s: es demasiado grande para la vista (el tope es %s). Se muestran las primeras líneas del código.", vbase.HumanSize(vm.Size), vbase.HumanSize(vcodigo.MaxNotebookBytes))
	}
	tx := vm.Ref.Tx
	l := vm.L
	key := fmt.Sprintf("cuaderno:%s:%s:%d:%s", s.ambito(ctx, p), vm.Info.Hash, tx, rel)
	nb, err := memoPainted(ctx, s.cache, key, func() (*vbase.NBVM, error) {
		data, _, err := s.jd.ReadFile(ctx, p.JigdProject, tx, rel, vcodigo.MaxNotebookBytes)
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
		return vcodigo.BuildNotebook(ctx, parsed, md.Options{
			Dir:      dir,
			FileBase: l.FileBase(tx),
			RawBase:  l.RawBase(tx),
		}), nil
	})
	if err != nil {
		var je *visorError
		if errors.As(err, &je) {
			return vm.Fall("No se pudo leer como notebook: %s Se muestra el código.", vcodigo.CapitalizeEnd(je.msg))
		}
		return vm.Fall("No se pudo leer el notebook: %s Se muestra el código.", vcodigo.CapitalizeEnd(err.Error()))
	}
	vm.Kind, vm.BState = vbase.KindNotebook, vbase.BlameNone
	vm.V.Alt = true
	vm.V.NB = nb
	meta := vbase.PluralMiles(len(nb.Cells), "celda", "celdas")
	if nb.Lang != "" {
		meta += " · " + nb.Lang
	}
	meta += " · nbformat " + nb.Version
	vm.V.Meta = meta
	s.fillAuthor(ctx, vm, p)
	return true
}

// imageSize lee las medidas de la cabecera; de GIF y WebP sin su decodificador.
func imageSize(head []byte) (image.Config, string, error) {
	if w, h, format, ok := imaging.HeaderSize(head); ok {
		return image.Config{Width: w, Height: h}, format, nil
	}
	return image.DecodeConfig(bytes.NewReader(head))
}
