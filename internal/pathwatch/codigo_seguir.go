package pathwatch

// Llevar una función o un tramo de líneas a través de un cambio. Una función se busca por su nombre en lo que dejó el cambio;
// unas líneas, por el diff (histlineas.Forward) y, si se movieron, por su texto. Cuando no se puede saber, se dice (fateLost) y
// desde ahí se sigue el archivo entero.

import (
	"context"
	"errors"
	"slices"
	"strings"
	"unicode"

	"jighub/internal/histlineas"
	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/symbols"
	"jighub/internal/textos"
)

// Source es lo que se le pregunta a jig para seguir código.
type Source interface {
	DiffPath(ctx context.Context, project string, tx any, path string) (jigd.Diff, error)
	DiffStat(ctx context.Context, project string, tx uint64) (jigd.Diff, error)
	ReadFile(ctx context.Context, project string, tx uint64, path string, maxBytes int64) ([]byte, jigd.CatInfo, error)
}

const (
	MaxSpan      = 1000 // líneas de un tramo seguido
	maxOthers    = 20   // otros archivos de un cambio donde se busca lo movido
	maxSameName  = 32   // definiciones con el mismo nombre en un archivo
	substantial  = 16   // letras y números que hacen falta para reconocer un tramo por su texto
	maxDiffBytes = 1 << 20
)

var (
	ErrSpec      = idioma.NuevoError(textos.EnjambreAgentesRutaDeque)
	ErrNotThere  = idioma.NuevoError(textos.EnjambreAgentesRutaNoEsta)
	ErrAmbiguous = idioma.NuevoError(textos.EnjambreAgentesRutaAmbigua)
	ErrAnalyze   = idioma.NuevoError(textos.EnjambreAgentesRutaSinAnalisis)
	ErrUsers     = idioma.NuevoError(textos.EnjambreAgentesRutaUsos)
)

// CodeSpec es lo que alguien pide seguir: una función o un tipo (Symbol, «nombre» o «Tipo.nombre») o unas líneas. Con Symbol,
// From solo elige entre varias definiciones.
type CodeSpec struct {
	Path     string
	Symbol   string
	From, To int
	// Users: que el aviso diga quién la usa. Solo con Symbol.
	Users bool
}

// mark es por dónde va lo seguido.
type mark struct {
	Path     string
	Symbol   string
	Scope    string
	From, To int
	Lost     bool
}

type fate int

const (
	fateSame    fate = iota // igual, quizá en otras líneas
	fateChanged             // cambió
	fateMoved               // se fue a otro archivo
	fateLost                // no se puede saber dónde quedó
)

type definition struct {
	name, scope string
	from, to    int
	body        string
}

func splitLines(data []byte) []string {
	if len(data) == 0 {
		return nil
	}
	return strings.Split(strings.TrimSuffix(symbols.Normalize(data), "\n"), "\n")
}

// definitions son las definiciones de path que keep acepta, con su texto entero.
func definitions(path string, data []byte, keep func(name, scope string) bool) []definition {
	if data == nil || symbols.Skip(path, data) != "" {
		return nil
	}
	lang := symbols.LangOf(path)
	if lang == "" {
		return nil
	}
	lines := splitLines(data)
	var out []definition
	var extent func(int) int
	for _, s := range symbols.Extract(lang, data) {
		if s.Line < 1 || s.Line > len(lines) || !keep(s.Name, s.Scope) {
			continue
		}
		if extent == nil {
			extent = symbols.Extender(lang, data)
		}
		end := min(max(extent(s.Line), s.Line), len(lines))
		out = append(out, definition{name: s.Name, scope: s.Scope, from: s.Line, to: end,
			body: strings.TrimSpace(strings.Join(lines[s.Line-1:end], "\n"))})
		if len(out) >= maxSameName {
			break
		}
	}
	return out
}

// closest es la definición más cercana a line.
func closest(defs []definition, line int) definition {
	return slices.MinFunc(defs, func(a, b definition) int { return abs(a.from-line) - abs(b.from-line) })
}

func abs(n int) int { return max(n, -n) }

// locate convierte lo pedido en una marca sobre el contenido de ahora.
func locate(data []byte, in CodeSpec) (mark, error) {
	if in.Symbol == "" {
		if in.To == 0 {
			in.To = in.From
		}
		if in.From < 1 || in.To < in.From || in.To-in.From >= MaxSpan {
			return mark{}, ErrSpec
		}
		if in.To > len(splitLines(data)) {
			return mark{}, ErrNotThere
		}
		return mark{Path: in.Path, From: in.From, To: in.To}, nil
	}
	if symbols.LangOf(in.Path) == "" || symbols.Skip(in.Path, data) != "" {
		return mark{}, ErrAnalyze
	}
	defs := definitions(in.Path, data, func(name, scope string) bool {
		return name == in.Symbol || scope != "" && scope+"."+name == in.Symbol
	})
	switch {
	case len(defs) == 0:
		return mark{}, ErrNotThere
	case len(defs) > 1 && in.From == 0:
		return mark{}, ErrAmbiguous
	}
	d := closest(defs, in.From)
	return mark{Path: in.Path, Symbol: d.name, Scope: d.scope, From: d.from, To: d.to}, nil
}

// read es el archivo en @tx; found es false si no estaba.
func read(ctx context.Context, src Source, project string, tx uint64, path string) (data []byte, found bool, err error) {
	data, _, err = src.ReadFile(ctx, project, tx, path, symbols.MaxBytes)
	switch {
	case jigd.IsNotFound(err):
		return nil, false, nil
	case err != nil:
		return nil, false, err
	}
	if data == nil {
		data = []byte{}
	}
	return data, true, nil
}

// step lleva at a través de @tx. Un archivo demasiado grande para leerlo es «no se puede saber».
func step(ctx context.Context, src Source, project string, tx uint64, at mark) (mark, fate, error) {
	next, f, err := stepRead(ctx, src, project, tx, at)
	var big *jigd.ContentTooLarge
	if errors.As(err, &big) || jigd.IsUnsupportedFile(err) {
		return lost(at, at.Path), fateLost, nil
	}
	return next, f, err
}

func lost(at mark, path string) mark {
	at.Path, at.Lost = path, true
	return at
}

func stepRead(ctx context.Context, src Source, project string, tx uint64, at mark) (mark, fate, error) {
	old, found, err := read(ctx, src, project, tx-1, at.Path)
	if err != nil {
		return at, fateSame, err
	}
	if !found {
		return lost(at, at.Path), fateLost, nil
	}
	path := at.Path
	now, found, err := read(ctx, src, project, tx, path)
	if err != nil {
		return at, fateSame, err
	}
	if !found { // borrado o renombrado
		all, err := src.DiffStat(ctx, project, tx)
		if err != nil {
			return at, fateSame, err
		}
		for _, f := range all.Files {
			if f.Op == "rename" && f.OldPath == at.Path {
				path = f.Path
				if now, found, err = read(ctx, src, project, tx, path); err != nil {
					return at, fateSame, err
				}
				break
			}
		}
	}
	if at.Symbol != "" {
		return stepSymbol(ctx, src, project, tx, at, path, old, now, found)
	}
	return stepLines(ctx, src, project, tx, at, path, old, now, found)
}

// elsewhere busca con match en los demás archivos a los que @tx añadió algo.
func elsewhere(ctx context.Context, src Source, project string, tx uint64, skip string, match func(path string, data []byte) (mark, bool)) (mark, bool, error) {
	all, err := src.DiffStat(ctx, project, tx)
	if err != nil {
		return mark{}, false, err
	}
	tried := 0
	for _, f := range all.Files {
		if f.Path == skip || f.Binary || f.Op == "delete" || f.Added == 0 {
			continue
		}
		if tried++; tried > maxOthers {
			break
		}
		data, found, err := read(ctx, src, project, tx, f.Path)
		var big *jigd.ContentTooLarge
		if errors.As(err, &big) {
			continue
		}
		if err != nil {
			return mark{}, false, err
		}
		if !found {
			continue
		}
		if m, ok := match(f.Path, data); ok {
			return m, true, nil
		}
	}
	return mark{}, false, nil
}

func stepSymbol(ctx context.Context, src Source, project string, tx uint64, at mark, path string, old, now []byte, found bool) (mark, fate, error) {
	same := func(name, scope string) bool { return name == at.Symbol && scope == at.Scope }
	olds := definitions(at.Path, old, same)
	if len(olds) == 0 {
		return lost(at, path), fateLost, nil
	}
	prev := closest(olds, at.From)
	to := func(p string, d definition) mark {
		return mark{Path: p, Symbol: at.Symbol, Scope: at.Scope, From: d.from, To: d.to}
	}
	identical := func(defs []definition) (definition, bool) {
		if i := slices.IndexFunc(defs, func(d definition) bool { return d.body == prev.body }); i >= 0 {
			return defs[i], true
		}
		return definition{}, false
	}
	if found {
		news := definitions(path, now, same)
		if d, ok := identical(news); ok {
			if path != at.Path {
				return to(path, d), fateMoved, nil
			}
			return to(path, d), fateSame, nil
		}
		if len(news) > 0 {
			if path != at.Path {
				return to(path, closest(news, at.From)), fateMoved, nil
			}
			return to(path, closest(news, at.From)), fateChanged, nil
		}
	}
	m, ok, err := elsewhere(ctx, src, project, tx, path, func(p string, data []byte) (mark, bool) {
		defs := definitions(p, data, same)
		if d, ok := identical(defs); ok {
			return to(p, d), true
		}
		return mark{}, false
	})
	if err != nil {
		return at, fateSame, err
	}
	if ok {
		return m, fateMoved, nil
	}
	return lost(at, path), fateLost, nil
}

// positions son las líneas (desde 1) donde block está seguido y tal cual.
func positions(lines, block []string) (out []int) {
	for i := 0; i+len(block) <= len(lines) && len(out) < maxSameName; i++ {
		if slices.Equal(lines[i:i+len(block)], block) {
			out = append(out, i+1)
		}
	}
	return out
}

// recognizable dice si el texto basta para reconocer el tramo en otro sitio: unas llaves sueltas están en todas partes.
func recognizable(block []string) bool {
	n := 0
	for _, l := range block {
		for _, r := range l {
			if unicode.IsLetter(r) || unicode.IsDigit(r) {
				n++
			}
		}
	}
	return n >= substantial
}

func stepLines(ctx context.Context, src Source, project string, tx uint64, at mark, path string, old, now []byte, found bool) (mark, fate, error) {
	was := splitLines(old)
	if at.From < 1 || at.To < at.From || at.To > len(was) {
		return lost(at, path), fateLost, nil
	}
	block := was[at.From-1 : at.To]
	to := func(p string, from int) mark { return mark{Path: p, From: from, To: from + len(block) - 1} }
	moved := func() (mark, bool, error) {
		if !recognizable(block) {
			return mark{}, false, nil
		}
		return elsewhere(ctx, src, project, tx, path, func(p string, data []byte) (mark, bool) {
			if found := positions(splitLines(data), block); len(found) == 1 {
				return to(p, found[0]), true
			}
			return mark{}, false
		})
	}
	var next []string
	if found {
		next = splitLines(now)
	}
	var nfrom, nto int
	understood := false
	if found && path == at.Path {
		d, err := src.DiffPath(ctx, project, tx, path)
		if err != nil {
			return at, fateSame, err
		}
		for _, f := range d.Files {
			if f.Path != path || f.Binary || f.Diff == "" || len(f.Diff) > maxDiffBytes {
				continue
			}
			var touched, ok bool
			nfrom, nto, touched, ok = histlineas.Forward(f.Diff, at.From, at.To)
			if ok && !touched && nfrom >= 1 && nto <= len(next) && slices.Equal(next[nfrom-1:nto], block) {
				return to(path, nfrom), fateSame, nil
			}
			understood = ok && touched
		}
	}
	// Tocadas, renombrado o sin diff legible: ¿está el mismo texto en algún sitio?
	if found {
		if at2 := positions(next, block); len(at2) == 1 || len(at2) > 1 && recognizable(block) {
			best := slices.MinFunc(at2, func(a, b int) int { return abs(a-at.From) - abs(b-at.From) })
			if path != at.Path {
				return to(path, best), fateMoved, nil
			}
			return to(path, best), fateSame, nil
		}
	}
	if !understood || nto < nfrom {
		m, ok, err := moved()
		if err != nil {
			return at, fateSame, err
		}
		if ok {
			return m, fateMoved, nil
		}
		return lost(at, path), fateLost, nil
	}
	nfrom, nto = max(nfrom, 1), min(nto, len(next))
	if nto < nfrom || nto-nfrom >= MaxSpan {
		return lost(at, path), fateLost, nil
	}
	return mark{Path: path, From: nfrom, To: nto}, fateChanged, nil
}

// What nombra lo seguido: «Tipo.nombre» o las líneas, en español.
func what(symbol, scope string, from, to int) string {
	return whatIn(idioma.Con(context.Background(), "es"), symbol, scope, from, to)
}

// whatIn es what en el idioma de ctx.
func whatIn(ctx context.Context, symbol, scope string, from, to int) string {
	if symbol != "" {
		if scope != "" {
			symbol = scope + "." + symbol
		}
		return "«" + symbol + "»"
	}
	if from == to {
		return textos.EnjambreAgentesRutaLaLinea.T(ctx, from)
	}
	return textos.EnjambreAgentesRutaLasLineas.T(ctx, from, to)
}
