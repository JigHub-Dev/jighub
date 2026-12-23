package web

import (
	"bytes"
	"context"
	"html"
	"io"
	"log/slog"
	"net/http"
	"path"
	"strconv"
	"strings"
	"unicode/utf8"

	"jighub/internal/highlight"
	"jighub/internal/ocultos"
	"jighub/internal/store"
	"jighub/internal/symbols"
	"jighub/internal/tope"
)

// Un archivo de texto de más de 1 MiB se lee por partes. La parte k son las líneas que EMPIEZAN en sus 256 KiB
// ([(k-1)·S, k·S)), así que ninguna línea queda partida entre dos ni se pierde, y sus números son los del archivo (hay que
// contar los saltos desde el principio: por eso hay un tope de tamaño). Solo la primera lleva color.

const (
	partBytes     = hugeHeadBytes
	maxPagedBytes = 64 << 20
)

// PartsVM es por dónde va quien lee un archivo grande por partes.
type PartsVM struct {
	N, Count   int
	From, To   int    // líneas que se ven; 0 si esta parte no tiene ninguna
	Prev, Next string // direcciones; vacías en los extremos
	Action     string // la vista del archivo, para «Ir a la línea»
	Cut        bool   // una línea de más de dos partes, o demasiadas líneas: no se ve entera
}

// paged dice si un archivo se ofrece por partes.
func paged(size int64) bool { return size > maxViewBytes && size <= maxPagedBytes }

func partCount(size int64) int { return int((size + partBytes - 1) / partBytes) }

// lineScan reparte un archivo en trozos que acaban en salto de línea (o donde se acaba la lectura), llevando la cuenta.
func lineScan(r io.Reader, visit func(seg []byte, pos int64, line int) bool) error {
	buf := make([]byte, 64<<10)
	var pos int64
	line := 0 // saltos vistos antes de seg
	for {
		n, err := r.Read(buf)
		for chunk := buf[:n]; len(chunk) > 0; {
			end := bytes.IndexByte(chunk, '\n') + 1
			if end == 0 {
				end = len(chunk)
			}
			seg := chunk[:end]
			if !visit(seg, pos, line) {
				return nil
			}
			pos += int64(len(seg))
			if seg[len(seg)-1] == '\n' {
				line++
			}
			chunk = chunk[end:]
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// readPart lee las líneas de la parte part (desde 1) de partes de size bytes. first es cuántas líneas hay antes de la primera.
// cut dice que se paró a mitad de una línea larguísima.
func readPart(r io.Reader, part int, size int64) (data []byte, first int, cut bool, err error) {
	from, to := int64(part-1)*size, int64(part)*size
	atStart := true // seg empieza una línea
	collecting := false
	err = lineScan(r, func(seg []byte, pos int64, line int) bool {
		if atStart {
			if pos >= to {
				return false
			}
			if !collecting && pos >= from {
				collecting, first = true, line
			}
		}
		atStart = seg[len(seg)-1] == '\n'
		if collecting {
			if int64(len(data)+len(seg)) > 2*size {
				data, cut = append(data, seg[:2*size-int64(len(data))]...), true
				data = wholeRunes(data)
				return false
			}
			data = append(data, seg...)
		}
		return true
	})
	return data, first, cut, err
}

// partOfLine dice en qué parte cae la línea line (desde 1); si el archivo es más corto, la última con líneas.
func partOfLine(r io.Reader, line int, size int64) (int, error) {
	part := 1
	atStart := true
	err := lineScan(r, func(seg []byte, pos int64, before int) bool {
		if atStart {
			part = int(pos/size) + 1
			if before+1 >= line {
				return false
			}
		}
		atStart = seg[len(seg)-1] == '\n'
		return true
	})
	return part, err
}

// fillPart arma la parte pedida de un archivo grande. false: no es texto que se pueda repartir y sigue la vía de siempre.
func (s *Server) fillPart(ctx context.Context, vm *FileVM, p store.Project, rel string) bool {
	count := partCount(vm.Info.Size)
	n := min(max(vm.Part, 1), count)
	_, release, err := tope.Heavy.Reserve(ctx, capped(16*partBytes))
	if err != nil {
		return false
	}
	defer release()
	f, _, err := s.jd.OpenContent(ctx, p.JigdProject, vm.Ref.Tx, rel)
	if err != nil {
		return false
	}
	defer f.Close()
	data, first, cut, err := readPart(f, n, partBytes)
	if err != nil {
		slog.WarnContext(ctx, "no se pudo leer una parte del archivo", "ruta", rel, "error", err)
		return false
	}
	if !utf8.Valid(data) {
		conv, enc := decodeText(data, false)
		if enc != encodingLatin1 { // un UTF-16 no se reparte: solo la primera parte lleva su marca
			return false
		}
		data, vm.Encoding = conv, enc
	}
	if bytes.IndexByte(data, 0) >= 0 {
		return false
	}
	var lines []string
	switch {
	case len(data) == 0:
	case n == 1 && vm.Encoding == "":
		hl := s.highlighted(ctx, vm.Info.Hash+":parte", rel, data)
		lines, vm.Lang = hl.Lines, hl.Lang
		if symbols.LangOf(rel) != "" && !hl.Plain {
			vm.Syms = true
			lines = s.linkModules(ctx, p, vm, data, s.linkSymbols(ctx, p, vm, data, hl.Lines))
		}
	default:
		for _, l := range strings.Split(highlight.Normalize(data), "\n") {
			lines = append(lines, html.EscapeString(l))
		}
	}
	if len(lines) > maxViewLines {
		lines, cut = lines[:maxViewLines], true
	}
	vm.Kind, vm.BState = KindHuge, BlameNone
	vm.Lines = ocultos.MarkLines(lines)
	vm.Ocultos = ocultos.Find(data)
	for i := range vm.Ocultos.Lines {
		vm.Ocultos.Lines[i] += first
	}
	vm.First, vm.Shown, vm.NLines = first, len(lines), len(lines)
	vm.Cols = maxCols(data)
	vm.Chunks = (len(lines) + chunkLines - 1) / chunkLines
	href := vm.L.File(vm.Path)
	part := func(k int) string { return href + "?parte=" + strconv.Itoa(k) }
	vm.Parts = &PartsVM{N: n, Count: count, Action: href, Cut: cut}
	if len(lines) > 0 {
		vm.Parts.From, vm.Parts.To = first+1, first+len(lines)
	}
	if n > 1 {
		vm.Parts.Prev = part(n - 1)
		vm.Perma += "?parte=" + strconv.Itoa(n) // el enlace a una línea tiene que abrir su parte
	}
	if n < count {
		vm.Parts.Next = part(n + 1)
	}
	s.fillAuthor(ctx, vm, p)
	return true
}

// jumpToLine atiende «Ir a la línea» (?linea=N) de un archivo por partes: lleva a la parte que la tiene.
func (s *Server) jumpToLine(w http.ResponseWriter, r *http.Request, vm *FileVM, p store.Project, rel string) bool {
	line, err := strconv.Atoi(strings.TrimSpace(r.URL.Query().Get("linea")))
	if err != nil || line < 1 || !paged(vm.Info.Size) || vm.Info.Target != "" || imageExt[strings.ToLower(path.Ext(rel))] != "" {
		return false
	}
	ctx := r.Context()
	_, release, err := tope.Heavy.Reserve(ctx, capped(partBytes))
	if err != nil {
		return false
	}
	defer release()
	f, _, err := s.jd.OpenContent(ctx, p.JigdProject, vm.Ref.Tx, rel)
	if err != nil {
		return false
	}
	defer f.Close()
	part, err := partOfLine(f, line, partBytes)
	if err != nil {
		return false
	}
	to := vm.L.File(vm.Path) + "?parte=" + strconv.Itoa(part)
	if vm.Source {
		to += "&fuente=1"
	}
	http.Redirect(w, r, to+"#L"+strconv.Itoa(line), http.StatusSeeOther)
	return true
}
