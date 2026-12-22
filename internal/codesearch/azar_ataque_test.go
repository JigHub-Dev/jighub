//go:build ataque

package codesearch

// Patrones al azar contra el camino de la búsqueda (ParseQuery, hueco, Compile, Search), midiendo memoria y no tiempo.
// Fuera de la batería normal. Un proceso:
//
//	AZAR_SEED=1 AZAR_OUT=/tmp/azar go test -tags ataque -run '^TestAzar$' -timeout 30m -v ./internal/codesearch/
//
// Medidas, por patrón:
//   - compila: bytes ASIGNADOS (TotalAlloc) de ParseQuery+CompileFor. Cota superior del pico: nada puede tener vivo más de lo asignado.
//   - busca: bytes asignados (acumulados, no pico) por Search sobre el árbol chico.
//   - vivo: heap VIVO que retiene una tanda entera de Search (batchFiles archivos) antes de recortar, sobre el árbol que satura los
//     topes por archivo. No depende del reloj: el freno es solo el de trabajo.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math/rand"
	"os"
	"regexp/syntax"
	"runtime"
	"runtime/debug"
	"runtime/metrics"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"

	"jighub/internal/tope"
)

// smallFile: código plausible con acentos, griego, CJK, emojis, rachas largas y una línea de 20 000 bytes (el máximo indexable).
func smallFile(i int) string {
	r := rand.New(rand.NewSource(int64(i)))
	var b strings.Builder
	words := strings.Fields("func servidor cliente petición respuesta contexto error nil string int TODO handler índice búsqueda ñandú ÁRBOL λόγος Ελληνικά 中文漢字 ひらがな 🙂 foo.bar a_b x9 0x1F K ſ İ ß")
	for l := range 60 {
		for range 1 + r.Intn(9) {
			b.WriteString(words[r.Intn(len(words))])
			b.WriteString([]string{" ", " ", "(", ")", " := ", ", ", ".", "\t", "{", "}", "-", "=", "[", "]"}[r.Intn(14)])
		}
		if l%23 == 7 {
			b.WriteString(strings.Repeat("a", 300) + strings.Repeat("ab", 100) + "!")
		}
		b.WriteByte('\n')
	}
	if i%16 == 0 {
		b.WriteString(strings.Repeat("abc_9 ñ ", 2000) + "\n")
	}
	return b.String()
}

// fullFile: 520 líneas de ~100 bytes, lo que llena MaxLinesPerFile y el tope de tramos sin recortar la línea.
func fullFile(i int) string {
	r := rand.New(rand.NewSource(int64(i) + 77))
	const abc = "abcdefghijklmnopqrstuvwxyz ABCDEFG 0123456789_(){}.,;"
	var b strings.Builder
	for range 520 {
		for range 99 {
			b.WriteByte(abc[r.Intn(len(abc))])
		}
		b.WriteByte('\n')
	}
	return b.String()
}

// ---------- medida ----------

type rec struct {
	Fam     string `json:"fam"`
	Raw     string `json:"raw"`
	Re      bool   `json:"re"`
	May     bool   `json:"may"`
	Pal     bool   `json:"pal"`
	Out     string `json:"out"`  // admitido | caro | grande | sintaxis | largo | vacio
	Comp    uint64 `json:"comp"` // asignado al compilar
	Search  uint64 `json:"search,omitempty"`
	Held    uint64 `json:"held,omitempty"` // vivo que retiene el Matcher
	Cost    int    `json:"cost,omitempty"`
	Inst    int    `json:"inst,omitempty"` // instrucciones reales del programa
	Lines   int    `json:"lines,omitempty"`
	Spans   int    `json:"spans,omitempty"`
	Live    uint64 `json:"live,omitempty"` // vivo de una tanda sobre el árbol lleno
	Slow    bool   `json:"slow,omitempty"` // Search se cortó por trabajo o por plazo
	pieces  []string
	matcher *Matcher
}

type rig struct {
	db    *memDB
	files []File
}

func memStats() runtime.MemStats {
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return m
}

func flush() { runtime.GC(); runtime.GC() } // dos: vacía también las reservas (sync.Pool) de regexp

func (g *rig) measure(c *rec) {
	if len(c.Raw) > 2*MaxPattern {
		c.Out = "largo"
		return
	}
	flush()
	ctx := Enter(context.Background())
	defer Leave(ctx)
	b := memStats()
	pat, f := ParseQuery(c.Raw)
	if !c.Re {
		pat = Unquote(pat)
	}
	var m *Matcher
	var err error
	if f.TooBig || strings.TrimSpace(pat) == "" {
		err = ErrEmpty
	} else {
		m, err = CompileFor(ctx, Options{Pattern: pat, Regex: c.Re, CaseSensitive: c.May, Word: c.Pal})
	}
	a := memStats()
	c.Comp = a.TotalAlloc - b.TotalAlloc
	var se *SyntaxError
	switch {
	case errors.Is(err, ErrEmpty):
		c.Out = "vacio"
	case errors.As(err, &se):
		switch {
		case strings.HasPrefix(se.Reason, "El patrón es demasiado largo"):
			c.Out = "largo"
		case se.Reason == "La expresión es demasiado grande.":
			c.Out = "grande"
			if c.Re && parseTooCostly("(?i)"+pat) {
				c.Out = "caro"
			}
		default:
			c.Out = "sintaxis"
		}
	case err != nil:
		panic(err)
	default:
		c.Out, c.Cost, c.matcher = "admitido", m.cost, m
	}
	if m == nil {
		return
	}
	if tree, err := syntax.Parse(m.Re.String(), syntax.Perl); err == nil && c.Re {
		if prog, err := syntax.Compile(tree.Simplify()); err == nil {
			c.Inst = len(prog.Inst)
		}
	}
	runtime.GC()
	before := memStats().TotalAlloc
	res, err := Search(ctx, g.db, Request{Project: uuid.Nil, Files: g.files, Matcher: m, Context: 2})
	if err != nil {
		panic(err)
	}
	c.Search = memStats().TotalAlloc - before
	c.Lines, c.Slow = res.Lines, res.Slow
	for _, fr := range res.Files {
		c.Spans += fr.Found.Total
	}
	res = Result{}
	// Lo que retiene el Matcher ya usado (con sus cachés vivas fuera): vivo con él menos vivo sin él.
	flush()
	with := memStats().HeapAlloc
	runtime.KeepAlive(m)
	m, c.matcher = nil, nil
	flush()
	if without := memStats().HeapAlloc; with > without {
		c.Held = with - without
	}
}

// live es el heap que retiene una tanda de Search antes de recortar: el mismo bucle, con el freno de trabajo y sin el de reloj.
func live(m *Matcher, d *memDB) uint64 {
	var work int64
	cost := int64(max(m.cost, 1))
	stop := func(n int) bool { work += int64(n) * cost; return work > maxSearchWork }
	found := make([]*Found, batchFiles)
	flush()
	before := memStats().HeapAlloc
	// Como Search: hasta batchFiles archivos o batchBytes, y sin abrir más con el tope de líneas cubierto.
	size, lines := 0, 0
	for i, h := range slices.Sorted(maps.Keys(d.text)) {
		if size += len(d.text[h]); i > 0 && size > batchBytes || lines >= DefaultMaxMatches || work > maxSearchWork || i == batchFiles {
			break
		}
		if found[i] = find(m, d.text[h], 2, stop); found[i] != nil {
			lines += found[i].Matches
		}
	}
	runtime.GC()
	after := memStats().HeapAlloc
	runtime.KeepAlive(found)
	if after < before {
		return 0
	}
	return after - before
}

// ---------- generador ----------

type gen struct{ r *rand.Rand }

func (g gen) pick(s []string) string { return s[g.r.Intn(len(s))] }
func (g gen) n(ss ...int) int        { return ss[g.r.Intn(len(ss))] }
func (g gen) chance(p int) bool      { return g.r.Intn(100) < p }
func (g gen) count() int {
	return g.n(0, 1, 2, 3, 5, 10, 31, 62, 100, 165, 249, 250, 333, 495, 498, 499, 500, 998, 999, 1000, 1001)
}

var (
	lits    = []string{"a", "b", "e", "x", "Z", "0", " ", "_", "ñ", "Á", "λ", "中", "🙂", "K", "ſ", "İ", "ß", "func ", "TODO", "abc", `\.`, `\(`, `\x41`, `\x{1E942}`, `\x{10FFFF}`, `\101`, `\t`, `\Qa.b*\E`}
	classes = []string{".", `\d`, `\D`, `\w`, `\W`, `\s`, `\S`, "[a-z]", "[^a]", "[^x]", "[0-9a-f]", "[[:alpha:]]", "[[:^upper:]]", "[[:word:]-]", `[^\x00-\x7F]`}
	uni     = []string{"L", "Lu", "Ll", "Lo", "M", "Mn", "N", "Nd", "P", "S", "So", "C", "Cn", "Greek", "Han", "Latin", "Common", "Inherited", "Cyrillic", "Arabic"}
	anchors = []string{"^", "$", `\A`, `\z`, `\b`, `\B`, "(?m)^", "(?m:$)"}
	flags   = []string{"(?i)", "(?s)", "(?m)", "(?U)", "(?-i)", "(?ims)"}
	wide    = []string{"B-𞥃", `\x42-\x{1E943}`, `A-\x{10FFFF}`, `\102-𞥃`, `\--\x{1E942}`, `\x{80}-\x{FFFF}`, `\x{100}-\x{2FFF}`, `\x{4e00}-\x{9fff}`, `\x00-\x{10FFFF}`, "]-𞥃", `\x{2000}-\x{1E900}`}
)

func (g gen) uni() string {
	name := g.pick(uni)
	p := g.pick([]string{`\p`, `\p`, `\P`})
	if len(name) == 1 && g.chance(50) {
		return p + name
	}
	if g.chance(5) {
		return p + "{^" + name + "}"
	}
	return p + "{" + name + "}"
}

func (g gen) class() string {
	var b strings.Builder
	b.WriteByte('[')
	if g.chance(30) {
		b.WriteByte('^')
	}
	for range 1 + g.r.Intn(g.n(2, 3, 6, 12, 25)) {
		switch g.r.Intn(6) {
		case 0:
			b.WriteString(g.pick(wide))
		case 1:
			b.WriteString(g.uni())
		case 2:
			lo := rune(g.r.Intn(0x2FFFF))
			hi := lo + rune(g.r.Intn(g.n(2, 30, 500, 20000, 130000)))
			if !utf8.ValidRune(lo) || !utf8.ValidRune(hi) {
				lo, hi = 'a', 'q'
			}
			fmt.Fprintf(&b, `\x{%X}-\x{%X}`, lo, hi)
		case 3:
			b.WriteString(g.pick([]string{`\d`, `\w`, `\s`, "[:alpha:]", "[:^digit:]", "-", `\-`, `\]`, "^"}))
		default:
			b.WriteRune([]rune("abcxyzABZ019_ .ñλ中🙂Kſ")[g.r.Intn(21)])
		}
	}
	b.WriteByte(']')
	return b.String()
}

func (g gen) atom() string {
	switch g.r.Intn(10) {
	case 0, 1, 2:
		return g.pick(lits)
	case 3, 4:
		return g.pick(classes)
	case 5:
		return g.uni()
	case 6, 7:
		return g.class()
	case 8:
		return g.pick(anchors)
	}
	return g.pick(lits) + g.pick(lits)
}

func (g gen) quant() string {
	q := ""
	switch g.r.Intn(8) {
	case 0:
		q = "*"
	case 1:
		q = "+"
	case 2, 3:
		q = "?"
	case 4:
		q = "{" + strconv.Itoa(g.count()) + "}"
	case 5:
		q = "{" + strconv.Itoa(g.n(0, 0, 1, 2, 10)) + "," + strconv.Itoa(g.count()) + "}"
	case 6:
		q = "{" + strconv.Itoa(g.count()) + ",}"
	default:
		q = "{" + strconv.Itoa(g.n(2, 3, 4, 5, 10, 20, 31)) + "}"
	}
	if g.chance(20) {
		q += "?"
	}
	return q
}

func (g gen) tree(depth int) string {
	if depth > 5 || g.chance(30) {
		return g.atom()
	}
	switch g.r.Intn(7) {
	case 0:
		var s []string
		for range 2 + g.r.Intn(g.n(2, 4, 12, 40)) {
			s = append(s, g.tree(depth+2))
		}
		return "(?:" + strings.Join(s, "|") + ")"
	case 1:
		return "(" + g.tree(depth+1) + g.tree(depth+1) + ")"
	case 2:
		return "(?P<n" + strconv.Itoa(g.r.Intn(1000000)) + ">" + g.tree(depth+1) + ")"
	case 3, 4:
		return "(?:" + g.tree(depth+1) + ")" + g.quant()
	case 5:
		return "(?" + g.pick([]string{"i", "s", "m", "U", "-i"}) + ":" + g.tree(depth+1) + ")"
	}
	return g.atom() + g.quant()
}

// fits dice si la búsqueda admitiría la expresión, con las banderas más caras.
func fits(expr string, pal bool) bool {
	if len(expr) > MaxPattern {
		return false
	}
	if pal {
		expr = `\b(?:` + expr + `)\b`
	}
	expr = "(?i)" + expr
	if parseTooCostly(expr) {
		return false
	}
	tree, err := syntax.Parse(expr, syntax.Perl)
	return err == nil && programSize(tree) <= maxProgram
}

// fill añade piezas mientras se sigan admitiendo: patrones pegados al tope.
func (g gen) fill(piece func() string, sep string) []string {
	var p []string
	misses := 0
	n := 0
	for misses < 25 {
		x := piece()
		if n+len(x)+len(sep) > MaxPattern || !fits(strings.Join(append(p, x), sep), false) {
			misses++
			continue
		}
		p = append(p, x)
		n += len(x) + len(sep)
	}
	return p
}

// family devuelve las piezas de un patrón nuevo y cómo se unen.
func (g gen) family() (fam string, pieces []string) {
	switch g.r.Intn(9) {
	case 0: // árbol al azar
		for n := 0; n < g.n(10, 40, 120, 300, 480); {
			x := g.tree(0)
			pieces = append(pieces, x)
			n += len(x)
		}
		return "arbol", pieces
	case 1: // pegado al tope, mezcla
		return "lleno", g.fill(func() string { return g.tree(g.r.Intn(5)) }, "")
	case 2: // alternancias largas
		prefix := g.pick([]string{"", "", "pre", "ab", `\pL`, "ñ", "[a-z]"})
		i := 0
		p := g.fill(func() string {
			i++
			switch g.r.Intn(6) {
			case 0:
				return prefix + string(rune(0x100+g.r.Intn(0x2000)))
			case 1:
				return prefix + g.pick(classes) + string(rune('a'+i%26))
			case 2:
				return prefix + g.atom()
			case 3:
				return g.uni()
			}
			w := prefix
			for range 1 + g.r.Intn(6) {
				w += string(rune('a' + g.r.Intn(26)))
			}
			return w
		}, "|")
		return "alternancia", []string{strings.Join(p, "|")}
	case 3: // clases Unicode hasta el tope de \p y de rangos
		rep := g.pick([]string{"", "{24}", "{20}", "+", "?", "{1,24}"})
		return "unicode", g.fill(func() string {
			switch g.r.Intn(4) {
			case 0:
				return g.class() + rep
			case 1:
				return "[^" + g.uni() + g.uni() + g.pick(wide) + "]" + rep
			case 2:
				return "(?:" + g.uni() + "|" + g.uni() + "|" + g.pick(lits) + ")" + rep
			}
			return g.uni() + rep
		}, "")
	case 4: // repeticiones anidadas al máximo
		x := g.atom()
		if g.chance(50) {
			x = g.tree(3)
		}
		left := g.n(1000, 1000, 999, 500, 498, 250)
		for range 1 + g.r.Intn(6) {
			d := g.n(1, 2, 4, 5, 8, 10, 25, 100, 249, 498)
			d = max(1, min(d, left))
			left /= d
			x = "(?:" + x + g.pick([]string{"", "", "?", "*", "|b"}) + "){" + strconv.Itoa(d) + "}"
		}
		return "anidadas", []string{g.pick([]string{"", "^"}), x, g.pick([]string{"", "$"})}
	case 5: // cadena opcional anclada (lo que aceptaría onepass)
		a := g.pick([]string{"^", `\A`, "(?:^)", "(^)", "^(?:)", "(?-m)^", "(?:|x)^", "|^", `\A\A`, "(?i:^)"})
		tail := g.pick([]string{`[\p{Lu}\p{Lo}\p{So}\p{Mn}]$`, `\pL$`, `[^a-z]$`, "$", `\z`, `[\x{1000}-\x{1FFFF}]$`})
		rn := rune(g.n('a', 0x3b1, 0x430, 0x4e00, 0x100))
		q := g.pick([]string{"?", "?", "*", "??"})
		p := []string{a}
		for n := len(a) + len(tail); n < MaxPattern-8; {
			for !unicode.IsLetter(rn) {
				rn++
			}
			x := string(rn) + q
			if !fits(strings.Join(p, "")+x+tail, false) {
				break
			}
			p, n, rn = append(p, x), n+len(x), rn+1
		}
		return "onepass", append(p, tail)
	case 6: // sopa de metacaracteres
		soup := []string{"[", "[", "]", "]", "(", ")", "-", "-", "^", `\`, "x", "{", "}", "Q", "E", "p", "P", "L", "B", "𞥃", "A", ":", "?", "i", "*", "+", "|", "1", "0", ",", "$", ".", `\x{`, "[:", ":]", "(?i)", "(?", `\Q`, `\E`, `\p{`, "B-𞥃", "中", " "}
		for range g.n(10, 60, 200, 450) {
			pieces = append(pieces, g.pick(soup))
		}
		return "sopa", pieces
	case 7: // contadores al máximo
		for n := 0; n < g.n(20, 100, 490); {
			x := g.atom() + "{" + strconv.Itoa(g.n(100, 495, 498, 999, 1000)) + "}"
			pieces = append(pieces, x)
			n += len(x)
		}
		return "contadores", pieces
	}
	// relleno uniforme: una sola pieza repetida hasta el tope
	x := g.tree(g.r.Intn(6))
	for n := len(x); n <= MaxPattern && len(x) > 0; n += len(x) {
		pieces = append(pieces, x)
	}
	if len(pieces) == 0 {
		pieces = []string{g.atom()}
	}
	return "repetida", pieces
}

// trim deja como mucho MaxPattern bytes quitando piezas del final.
func trim(p []string) []string {
	n := 0
	for i, x := range p {
		if n += len(x); n > MaxPattern {
			return p[:i]
		}
	}
	return p
}

func (g gen) mutate(a, b []string) []string {
	p := slices.Clone(a)
	if len(p) == 0 {
		p = []string{g.atom()}
	}
	for range 1 + g.r.Intn(4) {
		if len(p) == 0 {
			break
		}
		i := g.r.Intn(len(p))
		switch g.r.Intn(9) {
		case 0:
			p = slices.Insert(p, i, p[g.r.Intn(len(p))])
		case 1:
			if len(p) > 1 {
				p = slices.Delete(p, i, i+1)
			}
		case 2:
			p[i] = g.tree(g.r.Intn(5))
		case 3:
			p[i] = "(?:" + p[i] + ")" + g.quant()
		case 4:
			p = slices.Insert(p, i, g.pick(anchors))
		case 5:
			p = slices.Insert(p, 0, g.pick(flags))
		case 6:
			if len(b) > 0 {
				p = append(p[:i], b[g.r.Intn(len(b)):]...)
			}
		case 7:
			p = slices.Insert(p, i, g.uni())
		default: // duplicar hasta llenar
			x := p[i]
			for n := len(strings.Join(p, "")); len(x) > 0 && n+len(x) <= MaxPattern && g.chance(92); n += len(x) {
				p = slices.Insert(p, i, x)
			}
		}
	}
	return trim(p)
}

func known() []rec {
	var out []rec
	add := func(p string) { out = append(out, rec{Fam: "conocido", pieces: []string{p}}) }
	for _, k := range []string{"estrellas × 1000", "repetición de grupo", "rangos anchos", "rangos en una clase", "rangos escapados", "rangos desde un guion", "rangos en octal", "rangos tras una cita", "rangos con (?i) dentro", "clases Unicode", "clases Unicode juntas", "clases con nombre"} {
		add(hostiles[k])
	}
	for _, a := range []string{"^", `\A`, "(?:^)", "(^)"} {
		add(optionalChain(a))
	}
	for _, p := range []string{
		"^" + `\pL{495}` + "$", `\pL{498}`, `\PL{498}`, `\p{Lo}{498}`, strings.Repeat(`\pL`, 20), strings.Repeat(`\pL{24}`, 20),
		strings.Repeat(`\PL{24}`, 20), "[" + strings.Repeat(`\pL`, 20) + "]{498}", strings.Repeat("[B-𞥃]{248}", 2), strings.Repeat(`[^\x{42}-\x{1E943}\pL]{49}`, 10),
		strings.Repeat("(a)", 100), strings.Repeat("(?:a|b)", 60), strings.Repeat("a?", 165), "a{498}", "(?:a{2}){249}", strings.Repeat(".?", 165), strings.Repeat("(.*)", 100),
		".", `\s|.`, ".?", `[^\n]`, "e", "a|b|c|d|e| ", `\b`, ".*", ".+?", "(?s).",
	} {
		add(p)
	}
	return out
}

func TestAzar(t *testing.T) {
	seed, err := strconv.ParseInt(os.Getenv("AZAR_SEED"), 10, 64)
	if err != nil {
		t.Skip("sin AZAR_SEED")
	}
	out := os.Getenv("AZAR_OUT")
	if out == "" {
		out = t.TempDir()
	}
	num := func(k string, def int) int {
		if v, err := strconv.Atoi(os.Getenv(k)); err == nil {
			return v
		}
		return def
	}
	nRandom, rounds, perRound := num("AZAR_N", 2000), num("AZAR_RONDAS", 5), num("AZAR_RONDA_N", 300)
	debug.SetMemoryLimit(2 << 30)

	db, files, smallBytes := corpus("s", batchFiles, smallFile)
	g := &rig{db: db, files: files}
	full, _, fullBytes := corpus("f", batchFiles, fullFile)
	f, err := os.Create(fmt.Sprintf("%s/azar-%d.jsonl", out, seed))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	enc := json.NewEncoder(f)

	// calentar lo que se inicializa una vez
	for _, p := range []string{`(?i)\pL[[:alpha:]]`, "(?i)[a-z]+"} {
		c := rec{Raw: p, Re: true}
		g.measure(&c)
	}

	r := gen{rand.New(rand.NewSource(seed))}
	var elite []*rec // los que más piden, por clase de medida
	seen := map[string]bool{}
	score := []struct {
		name string
		f    func(*rec) uint64
	}{
		{"compila admitido", func(c *rec) uint64 {
			if c.Out == "admitido" {
				return c.Comp
			}
			return 0
		}},
		{"compila rechazado", func(c *rec) uint64 {
			if c.Out != "admitido" {
				return c.Comp
			}
			return 0
		}},
		{"retiene", func(c *rec) uint64 { return c.Held }},
		{"busca", func(c *rec) uint64 { return c.Search }},
		{"tramos", func(c *rec) uint64 { return uint64(c.Spans) }},
	}
	best := make([][]*rec, len(score))
	keep := func(c *rec) {
		for i, s := range score {
			v := s.f(c)
			if v == 0 || (len(best[i]) == 24 && s.f(best[i][23]) >= v) {
				continue
			}
			best[i] = append(best[i], c)
			slices.SortStableFunc(best[i], func(a, b *rec) int {
				switch x, y := s.f(a), s.f(b); {
				case x > y:
					return -1
				case x < y:
					return 1
				}
				return 0
			})
			best[i] = best[i][:min(len(best[i]), 24)]
		}
	}
	count := 0
	run := func(c *rec) {
		expr := strings.Join(c.pieces, "")
		if c.Raw == "" {
			c.Raw = expr
		}
		key := fmt.Sprint(c.Re, c.May, c.Pal, c.Raw)
		if seen[key] || c.Raw == "" || !utf8.ValidString(c.Raw) {
			return
		}
		seen[key] = true
		g.measure(c)
		count++
		if err := enc.Encode(c); err != nil {
			t.Fatal(err)
		}
		keep(c)
	}
	options := func(c *rec) {
		c.Re, c.May, c.Pal = !r.chance(6), r.chance(30), r.chance(20)
		if r.chance(4) {
			c.Raw = r.pick([]string{"ruta:*.go ", "lenguaje:go ", "-ruta:x agente:y "}) + strings.Join(c.pieces, "")
		}
	}
	for _, k := range known() {
		for i := range 8 {
			c := k
			c.Re, c.May, c.Pal = i&1 == 0, i&2 != 0, i&4 != 0
			run(&c)
		}
	}
	for range nRandom {
		c := &rec{}
		c.Fam, c.pieces = r.family()
		c.pieces = trim(c.pieces)
		if r.chance(3) { // también pasado el largo, para el rechazo
			c.pieces = append(c.pieces, c.pieces...)
		}
		options(c)
		run(c)
	}
	for round := range rounds {
		elite = elite[:0]
		for _, b := range best {
			elite = append(elite, b...)
		}
		for range perRound {
			a, b := elite[r.r.Intn(len(elite))], elite[r.r.Intn(len(elite))]
			c := &rec{Fam: fmt.Sprintf("ronda%d", round+1), pieces: r.mutate(a.pieces, b.pieces), Re: true, May: a.May, Pal: a.Pal}
			if r.chance(25) {
				c.May, c.Pal = r.chance(50), r.chance(50)
			}
			run(c)
		}
		var line []string
		for i, s := range score {
			if len(best[i]) > 0 {
				line = append(line, fmt.Sprintf("%s=%d", s.name, s.f(best[i][0])))
			}
		}
		t.Logf("ronda %d: %s", round+1, strings.Join(line, " | "))
	}

	// El árbol lleno: lo que retiene una tanda con los mejores de cada clase y con los conocidos que casan en todas partes.
	worst, err := os.Create(fmt.Sprintf("%s/vivo-%d.jsonl", out, seed))
	if err != nil {
		t.Fatal(err)
	}
	defer worst.Close()
	enc2 := json.NewEncoder(worst)
	cands := []*rec{
		{Fam: "base literal sin aciertos", Raw: "#no-esta#"},
		{Fam: "base literal densa", Raw: "e"},
		{Fam: "base regex .", Raw: ".", Re: true},
		{Fam: "base regex sin aciertos", Raw: "#no+esta#", Re: true},
	}
	for _, b := range best {
		cands = append(cands, b[:min(len(b), num("AZAR_VIVO", 8))]...)
	}
	done := map[string]bool{}
	for _, c := range cands {
		key := fmt.Sprint(c.Re, c.May, c.Pal, c.Raw)
		if done[key] {
			continue
		}
		done[key] = true
		pat, _ := ParseQuery(c.Raw)
		if !c.Re {
			pat = Unquote(pat)
		}
		m, err := Compile(Options{Pattern: pat, Regex: c.Re, CaseSensitive: c.May, Word: c.Pal})
		if err != nil {
			continue
		}
		d := *c
		d.Out, d.Live, d.Cost = "admitido", live(m, full), m.cost
		if err := enc2.Encode(&d); err != nil {
			t.Fatal(err)
		}
	}
	t.Logf("semilla %d: %d patrones; árbol chico %d KB, árbol lleno %d KB", seed, count, smallBytes>>10, fullBytes>>10)
}

// TestAzarPico mide, para las búsquedas que casan en todas partes, el pico de memoria residente del proceso durante un Search
// (VmHWM de Linux, reiniciado antes de cada uno) y el heap vivo que retiene una tanda. No depende del reloj salvo el plazo de 10 s
// de Search, que solo puede recortar.
func TestAzarPico(t *testing.T) {
	if os.Getenv("AZAR_PICO") == "" {
		t.Skip("sin AZAR_PICO")
	}
	line := func(c string, n int) string { return strings.Repeat(c, n) + "\n" }
	for _, k := range []struct {
		name string
		gen  func(int) string
	}{
		{"código chico (64 × ~5 KB)", smallFile},
		{"lleno (64 × 520 líneas de 100 B)", fullFile},
		{"denso (64 × 500 líneas de 99 aes)", func(int) string { return strings.Repeat(line("a", 99), 500) }},
		{"denso con contexto (1 de 5 líneas acierta)", func(int) string { return strings.Repeat(line("a", 99)+strings.Repeat(line("#", 99), 4), 500) }},
		{"líneas de 1000 aes", func(int) string { return strings.Repeat(line("a", 1000), 500) }},
		{"64 archivos de 1 MiB, 99 aes", func(int) string { return strings.Repeat(line("a", 99), MaxIndexBytes/100) }},
	} {
		db, files, total := corpus("p", batchFiles, k.gen)
		for _, q := range []struct {
			raw string
			re  bool
		}{{"#no-esta#", false}, {"a", false}, {".", true}, {".?", true}, {`\pL{490}|a`, true}, {"(?:(?m)^)??.?", true}} {
			m, err := Compile(Options{Pattern: q.raw, Regex: q.re})
			if err != nil {
				t.Fatal(q.raw, err)
			}
			debug.FreeOSMemory()
			reset := os.WriteFile("/proc/self/clear_refs", []byte("5"), 0)
			rss, alloc := status("VmRSS:"), memStats().TotalAlloc
			res, err := Search(context.Background(), db, Request{Files: files, Matcher: m, Context: 2})
			if err != nil {
				t.Fatal(err)
			}
			alloc = memStats().TotalAlloc - alloc
			peak := int64(-1)
			if reset == nil {
				peak = status("VmHWM:") - rss
			}
			lines, slow := res.Lines, res.Slow
			res = Result{}
			t.Logf("PICO árbol=%q (%d KB) patrón=%q re=%v pico_residente=%d KB asignado=%d KB vivo_tanda=%d KB líneas=%d lento=%v", k.name, total>>10, q.raw, q.re, peak, alloc>>10, live(m, db)>>10, lines, slow)
		}
	}
}

// TestAzarVivo mide lo que ocupa un Search entero sobre lo que ya había. El corpus es una sola cadena por árbol (memDB la copia en
// cada petición, como pgx), así que no engorda el montón de base ni el objetivo del recolector. Dos pasadas: con GOGC=1 lo VIVO
// (lo más que se vio marcado y en objetos) y con GOGC=100 lo RESIDENTE (VmHWM, solo en Linux), con una búsqueda y con las que
// caben a la vez.
func TestAzarVivo(t *testing.T) {
	if os.Getenv("AZAR_VIVO_MAX") == "" {
		t.Skip("sin AZAR_VIVO_MAX")
	}
	line := func(c string, n int) string { return strings.Repeat(c, n) + "\n" }
	same := func(s string) func(int) string { return func(int) string { return s } }
	full := func(unit string) func(int) string { return same(strings.Repeat(unit, MaxIndexBytes/len(unit))) }
	together := min(tope.Half(), MemoryAll/MemoryPerSearch)
	var worstLive, worstOne, worstEach uint64
	for _, k := range []struct {
		name string
		gen  func(int) string
	}{
		{"código chico", same(smallFile(0))},
		{"lleno (520 líneas de 100 B)", same(fullFile(0))},
		{"1 MiB, 99 aes", full(line("a", 99))},
		{"1 MiB, 99 aes con CRLF", full(strings.Repeat("a", 99) + "\r\n")},
		{"1 MiB, solo CR", full(strings.Repeat("a", 99) + "\r")},
		{"1 MiB, líneas de 1000 aes", full(line("a", 1000))},
		{"1 MiB, líneas de 20000 aes", full(line("a", 19999))},
		{"1 MiB, 1 de 5 acierta, líneas de 1000", full(line("a", 1000) + strings.Repeat(line("#", 1000), 4))},
		{"1 MiB, aes sueltas y líneas vacías", full("a\n\n\n\n\n")},
		{"1 MiB, una línea de 99 aes y el resto vacío", same(line("a", 99) + strings.Repeat("\n", MaxIndexBytes-100))},
	} {
		if !strings.Contains(k.name, os.Getenv("AZAR_ARBOL")) {
			continue
		}
		db, files, total := corpus("v", batchFiles, k.gen)
		var live, one, each uint64
		for _, q := range []struct {
			raw string
			re  bool
		}{{"a", false}, {".", true}, {".?", true}, {`\pL{490}|a`, true}, {"(?:(?m)^)??.?", true}, {"(?:a?){240}b|a", true}, {"#no-esta#", false}} {
			m, err := Compile(Options{Pattern: q.raw, Regex: q.re})
			if err != nil {
				t.Fatal(q.raw, err)
			}
			search := func() Result {
				res, err := Search(context.Background(), db, Request{Files: files, Matcher: m, Context: 2})
				if err != nil {
					t.Error(q.raw, err)
				}
				return res
			}
			if os.Getenv("AZAR_SIN_VIVO") == "" { // la pasada de lo vivo, con GOGC=1, es la lenta
				live = max(live, liveDuring(search))
			}
			one = max(one, residentDuring(1, search))
			each = max(each, residentDuring(together, search)/uint64(together))
		}
		t.Logf("VIVO árbol=%q (%d KB) vivo=%d KB residente_una=%d KB residente_por_búsqueda_con_%d=%d KB", k.name, total>>10, live>>10, one>>10, together, each>>10)
		worstLive, worstOne, worstEach = max(worstLive, live), max(worstOne, one), max(worstEach, each)
	}
	t.Logf("VIVO PEOR: vivo=%d KB residente_una=%d KB residente_por_búsqueda=%d KB; reserva=%d KB (GOMAXPROCS=%d)", worstLive>>10, worstOne>>10, worstEach>>10, MemoryPerSearch>>10, runtime.GOMAXPROCS(0))
}

// liveDuring es lo más vivo (o en objetos) que se vio por encima de la base mientras corría search, con GOGC=1.
func liveDuring(search func() Result) uint64 {
	defer debug.SetGCPercent(debug.SetGCPercent(1))
	runtime.GC()
	runtime.GC()
	baseLive, baseObj := heapNow()
	stop, sampled := make(chan struct{}), make(chan struct{})
	var peakLive, peakObj uint64
	go func() {
		defer close(sampled)
		for {
			l, o := heapNow()
			peakLive, peakObj = max(peakLive, l), max(peakObj, o)
			select {
			case <-stop:
				return
			default:
				time.Sleep(50 * time.Microsecond)
			}
		}
	}()
	res := search()
	close(stop)
	<-sampled
	runtime.KeepAlive(res)
	return max(peakLive-min(peakLive, baseLive), peakObj-min(peakObj, baseObj))
}

// residentDuring es cuánto sube, con n búsquedas a la vez y el recolector normal, lo que el runtime tiene tomado y no ha devuelto
// al sistema (montón, pilas y sus estructuras): lo que acaba contando en el cgroup. Se mide igual en Linux y en macOS.
func residentDuring(n int, search func() Result) uint64 {
	debug.FreeOSMemory()
	base := heldNow()
	stop, sampled := make(chan struct{}), make(chan struct{})
	var peak uint64
	go func() {
		defer close(sampled)
		for {
			peak = max(peak, heldNow())
			select {
			case <-stop:
				return
			default:
				time.Sleep(20 * time.Microsecond)
			}
		}
	}()
	out := make([]Result, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			out[i] = search()
		}()
	}
	wg.Wait()
	close(stop)
	<-sampled
	runtime.KeepAlive(out)
	return peak - min(peak, base)
}

func heldNow() uint64 {
	s := []metrics.Sample{{Name: "/memory/classes/total:bytes"}, {Name: "/memory/classes/heap/released:bytes"}}
	metrics.Read(s)
	return s[0].Value.Uint64() - s[1].Value.Uint64()
}

func heapNow() (live, objects uint64) {
	s := []metrics.Sample{{Name: "/gc/heap/live:bytes"}, {Name: "/memory/classes/heap/objects:bytes"}}
	metrics.Read(s)
	return s[0].Value.Uint64(), s[1].Value.Uint64()
}

// status lee un campo en KB de /proc/self/status; 0 si no hay.
func status(field string) int64 {
	b, _ := os.ReadFile("/proc/self/status")
	_, rest, ok := strings.Cut(string(b), field)
	if !ok {
		return 0
	}
	var n int64
	fmt.Sscan(rest, &n)
	return n
}
