package analysis

import (
	"bufio"
	"cmp"
	"errors"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"

	"jighub/internal/ajeno"
)

// Lectura de cobertura, línea a línea: el perfil de Go (`go test -coverprofile`) y lcov (los XML, en coverage_xml.go). Se guarda
// qué líneas se cubrieron y cuáles no, no las veces. En Go una línea con un bloque cubierto y otro sin cubrir cuenta como
// cubierta.

// FileCover es la cobertura de un archivo; las etiquetas son las columnas de InsertAnalysisCoverage.
type FileCover struct {
	Path    string  `json:"path"`
	Total   int     `json:"lines_total"`
	Covered int     `json:"lines_covered"`
	Hit     []int32 `json:"hit"`
	Miss    []int32 `json:"miss"`
}

// Coverage es un informe de cobertura leído.
type Coverage struct {
	Files          []FileCover
	Total, Covered int64
	Omitted        int // archivos sin una ruta del proyecto o por encima de los topes
	Unmatched      int // archivos de un XML que no casaron con uno solo del @N
	// UnmatchedFiles son los primeros MaxUnmatched de esos, como los nombra el informe.
	UnmatchedFiles []string
}

type span struct{ from, to int32 }

type acc struct{ all, hit []span }

// add junta con el anterior lo que le sigue: lcov trae una línea cada vez.
func add(list []span, s span, n *int) []span {
	if i := len(list) - 1; i >= 0 && s.from >= list[i].from && s.from <= list[i].to+1 {
		list[i].to = max(list[i].to, s.to)
		return list
	}
	*n++
	return append(list, s)
}

// merge ordena y une los tramos.
func merge(list []span) []span {
	slices.SortFunc(list, func(a, b span) int { return cmp.Compare(a.from, b.from) })
	out := list[:0]
	for _, s := range list {
		if i := len(out) - 1; i >= 0 && s.from <= out[i].to+1 {
			out[i].to = max(out[i].to, s.to)
			continue
		}
		out = append(out, s)
	}
	return out
}

// subtract es all sin cut; los dos ya unidos.
func subtract(all, cut []span) []span {
	var out []span
	i := 0
	for _, s := range all {
		for i < len(cut) && cut[i].to < s.from {
			i++
		}
		for j := i; j < len(cut) && cut[j].from <= s.to; j++ {
			if cut[j].from > s.from {
				out = append(out, span{s.from, cut[j].from - 1})
			}
			s.from = max(s.from, cut[j].to+1)
		}
		if s.from <= s.to {
			out = append(out, s)
		}
	}
	return out
}

func pairs(list []span) ([]int32, int) {
	out, n := make([]int32, 0, 2*len(list)), 0
	for _, s := range list {
		out = append(out, s.from, s.to)
		n += int(s.to-s.from) + 1
	}
	return out, n
}

type coverParser struct {
	strip     string
	lcov      bool
	files     map[string]*acc
	bad       map[string]bool // rutas que no se guardan, para contarlas una vez
	intervals int
}

// file devuelve donde se acumula ese archivo, o nil si no se guarda.
func (p *coverParser) file(raw string) *acc {
	strip := p.strip
	name := raw
	if p.lcov {
		name, strip = strings.ReplaceAll(name, "\\", "/"), strings.ReplaceAll(strip, "\\", "/")
	}
	path := cleanPath(name, strip, false)
	if a := p.files[path]; a != nil {
		return a
	}
	if path == "" || len(p.files) >= MaxFiles {
		if len(p.bad) < MaxFiles {
			p.bad[clip(raw, MaxPath, false)] = true
		}
		return nil
	}
	a := &acc{}
	p.files[path] = a
	return a
}

func (p *coverParser) mark(a *acc, from, to int, hit bool) error {
	if a == nil || from < 1 || to < from || to > MaxLine {
		return nil
	}
	s := span{int32(from), int32(to)}
	a.all = add(a.all, s, &p.intervals)
	if hit {
		a.hit = add(a.hit, s, &p.intervals)
	}
	if p.intervals > MaxIntervals {
		return ErrTooBig
	}
	return nil
}

func positive(count string) bool {
	n, err := strconv.ParseFloat(count, 64)
	return err == nil && n > 0
}

// goLine lee «archivo:línea.columna,línea.columna sentencias veces».
func (p *coverParser) goLine(text string) error {
	i := strings.LastIndexByte(text, ':')
	if i < 0 {
		return badReport("una línea del perfil de Go no tiene la forma esperada") // idioma: no
	}
	fields := strings.Fields(text[i+1:])
	if len(fields) != 3 {
		return badReport("una línea del perfil de Go no tiene la forma esperada") // idioma: no
	}
	a, b, ok := strings.Cut(fields[0], ",")
	start, _, ok1 := strings.Cut(a, ".")
	end, _, ok2 := strings.Cut(b, ".")
	from, err1 := strconv.Atoi(start)
	to, err2 := strconv.Atoi(end)
	if !ok || !ok1 || !ok2 || err1 != nil || err2 != nil {
		return badReport("una línea del perfil de Go no tiene la forma esperada") // idioma: no
	}
	if fields[1] == "0" { // un bloque sin sentencias no dice nada
		return nil
	}
	return p.mark(p.file(text[:i]), from, to, positive(fields[2]))
}

// ParseCoverage lee un informe en ese formato (go o lcov). strip es el principio de las rutas que sobra.
func ParseCoverage(r io.Reader, format, strip string) (out Coverage, err error) {
	defer ajeno.Red("cobertura", func(error) { out, err = Coverage{}, badReport("no se pudo analizar el informe") }) // idioma: no
	return parseCoverageHere(r, format, strip)
}

func parseCoverageHere(r io.Reader, format, strip string) (Coverage, error) {
	if format != FormatGo && format != FormatLCOV {
		return Coverage{}, badReport("formato de cobertura desconocido: usa go, lcov, cobertura, jacoco o clover") // idioma: no
	}
	p := &coverParser{strip: strip, lcov: format == FormatLCOV, files: map[string]*acc{}, bad: map[string]bool{}}
	sc := bufio.NewScanner(&limited{r: r})
	sc.Buffer(make([]byte, 64<<10), 64<<10)
	var (
		mode, record bool
		current      *acc
	)
	for sc.Scan() {
		text := strings.TrimSuffix(sc.Text(), "\r")
		if text == "" {
			continue
		}
		if !p.lcov {
			if strings.HasPrefix(text, "mode: ") { // varios perfiles pegados repiten la cabecera
				mode = true
				continue
			}
			if !mode {
				return Coverage{}, badReport("el perfil de Go empieza por «mode: ...»") // idioma: no
			}
			if err := p.goLine(text); err != nil {
				return Coverage{}, err
			}
			continue
		}
		if name, ok := strings.CutPrefix(text, "SF:"); ok {
			record, current = true, p.file(name)
		} else if text == "end_of_record" {
			current = nil
		} else if rest, ok := strings.CutPrefix(text, "DA:"); ok {
			parts := strings.Split(rest, ",")
			if len(parts) < 2 {
				continue
			}
			n, err := strconv.Atoi(parts[0])
			if err != nil {
				continue
			}
			if err := p.mark(current, n, n, positive(parts[1])); err != nil {
				return Coverage{}, err
			}
		}
	}
	if err := sc.Err(); errors.Is(err, bufio.ErrTooLong) || errors.Is(err, ErrTooBig) {
		return Coverage{}, ErrTooBig
	} else if err != nil {
		return Coverage{}, readErr(err)
	}
	if p.lcov && !record || !p.lcov && !mode {
		return Coverage{}, badReport("el informe no trae ningún archivo en ese formato") // idioma: no
	}
	return p.result(), nil
}

// result une los tramos de cada archivo y aplica el tope de lo que se guarda.
func (p *coverParser) result() Coverage {
	out := Coverage{Omitted: len(p.bad)}
	stored := 0
	for _, path := range slices.Sorted(maps.Keys(p.files)) {
		a := p.files[path]
		all, hit := merge(a.all), merge(a.hit)
		miss := subtract(all, hit)
		if len(all) == 0 {
			continue
		}
		if stored+len(hit)+len(miss) > MaxStored {
			out.Omitted++
			continue
		}
		stored += len(hit) + len(miss)
		f := FileCover{Path: path}
		var covered, missed int
		f.Hit, covered = pairs(hit)
		f.Miss, missed = pairs(miss)
		f.Covered, f.Total = covered, covered+missed
		out.Total += int64(f.Total)
		out.Covered += int64(f.Covered)
		out.Files = append(out.Files, f)
	}
	return out
}

// GoModule es la ruta del módulo de un go.mod: el perfil de Go nombra los archivos con ella delante.
func GoModule(gomod []byte) (out string) {
	defer ajeno.Red("cobertura", func(error) { out = "" })
	return goModuleHere(gomod)
}

func goModuleHere(gomod []byte) string {
	for l := range strings.Lines(string(gomod)) {
		fields := strings.Fields(l)
		if len(fields) >= 2 && fields[0] == "module" {
			return line(strings.Trim(fields[1], `"`), MaxPath)
		}
	}
	return ""
}

// Has dice si la línea n está en los pares [desde, hasta].
func Has(list []int32, n int) bool {
	for i := 0; i+1 < len(list); i += 2 {
		if int(list[i]) <= n && n <= int(list[i+1]) {
			return true
		}
	}
	return false
}
