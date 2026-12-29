package codesearch

import (
	"context"
	"errors"
	"reflect"
	"regexp"
	"regexp/syntax"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/tope"
)

// Patrones de menos de MaxPattern bytes que, compilados o solo analizados, piden megas o décimas de núcleo.
var hostiles = map[string]string{
	"estrellas × 1000":       "(?:" + strings.Repeat("a*", 245) + "){1000}",
	"repetición de grupo":    "(?:" + strings.Repeat("ab|", 150) + "c){1000}",
	"rangos anchos":          strings.Repeat("[B-𞥃]", 62),
	"rangos en una clase":    "[" + strings.Repeat("B-𞥃", 80) + "]",
	"rangos escapados":       strings.Repeat(`[\x42-\x{1E943}]`, 31),
	"rangos desde un guion":  strings.Repeat(`[\--\x{1E942}]`, 33),
	"rangos en octal":        strings.Repeat(`[\102-𞥃]`, 40),
	"rangos tras una cita":   `\Q\x{\E` + strings.Repeat("[B-𞥃]", 40) + "}",
	"rangos con (?i) dentro": "(?i)" + strings.Repeat("[^B-𞥃]", 50),
	"clases Unicode":         strings.Repeat(`\pL`, 166),
	"clases Unicode juntas":  "[" + strings.Repeat(`\PL`, 160) + "]",
	"clases con nombre":      strings.Repeat(`\p{Greek}\p{L}`, 35),
}

func allocated(f func()) uint64 {
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	f()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}

func wantTooBig(t *testing.T, name string, err error) {
	t.Helper()
	var se *SyntaxError
	if !errors.As(err, &se) || se.Reason != "La expresión es demasiado grande." {
		t.Errorf("%s: debía rechazarse por grande: %v", name, err)
	}
}

func TestHostilePatternsRejectedCheaply(t *testing.T) {
	for name, p := range hostiles {
		if len(p) > MaxPattern {
			t.Fatalf("%s mide %d bytes: lo pararía el largo", name, len(p))
		}
		for _, cs := range []bool{false, true} {
			var err error
			got := allocated(func() { _, err = Compile(Options{Pattern: p, Regex: true, CaseSensitive: cs}) })
			wantTooBig(t, name, err)
			if got > 1<<20 {
				t.Errorf("%s: rechazarlo asignó %d KB", name, got>>10)
			}
		}
	}
	// Los de clases no llegan ni a analizarse: su coste es del análisis.
	for name, p := range hostiles {
		if (strings.Contains(name, "rangos") || strings.Contains(name, "clases")) && !parseTooCostly("(?i)"+p) {
			t.Errorf("%s: se analizaría", name)
		}
	}
}

func visitor(ip string) context.Context {
	return tope.WithOrigin(authz.WithActor(context.Background(), func() authz.Actor { return authz.Actor{} }), ip)
}

func member(id uuid.UUID) context.Context {
	return authz.WithActor(context.Background(), func() authz.Actor { return authz.Actor{ID: id} })
}

// Muchos a la vez, con y sin cuenta: entre todos asignan poco, y ninguno llega a compilar lo que no cabe.
func TestHostilePatternsAtOnce(t *testing.T) {
	const n = 64
	patterns := make([]string, 0, len(hostiles))
	for _, p := range hostiles {
		patterns = append(patterns, p)
	}
	errs := make([]error, n)
	got := allocated(func() {
		var wg sync.WaitGroup
		for i := range n {
			wg.Add(1)
			go func() {
				defer wg.Done()
				ctx := member(uuid.New())
				if i%2 == 0 {
					ctx = visitor("192.0.2." + uuid.NewString())
				}
				ctx = Enter(ctx)
				defer Leave(ctx)
				_, errs[i] = CompileFor(ctx, Options{Pattern: patterns[i%len(patterns)], Regex: true})
			}()
		}
		wg.Wait()
	})
	rejected := 0
	for _, err := range errs {
		if errors.Is(err, ErrBusy) {
			continue
		}
		rejected++
		wantTooBig(t, "a la vez", err)
	}
	if rejected == 0 {
		t.Error("ninguno llegó a mirarse")
	}
	if got > 16<<20 {
		t.Errorf("%d patrones a la vez asignaron %d MB", n, got>>20)
	}
}

// Rechazar gasta del tiempo de quien lo pide; sin cuota no se mira ni el patrón.
func TestRejectedPatternSpendsQuota(t *testing.T) {
	for name, ctx := range map[string]context.Context{"con cuenta": member(uuid.New()), "sin cuenta": visitor("198.51.100.7")} {
		who, _, _ := tope.Who(ctx)
		used := func() time.Duration {
			spent.Lock()
			defer spent.Unlock()
			return spent.m[who].used
		}
		o := Options{Pattern: hostiles["rangos anchos"], Regex: true}
		_, err := CompileFor(ctx, o)
		wantTooBig(t, name, err)
		first := used()
		if first <= 0 {
			t.Fatalf("%s: rechazar no gastó cuota", name)
		}
		entered := Enter(ctx)
		_, err = CompileFor(entered, o)
		Leave(entered)
		wantTooBig(t, name, err)
		if used() <= first {
			t.Errorf("%s: con el hueco de Enter no gastó cuota", name)
		}
		charge(who, time.Now().Add(-budgetTime), time.Now())
		if _, err := CompileFor(ctx, o); !errors.Is(err, ErrQuota) {
			t.Errorf("%s: sin cuota: %v", name, err)
		}
	}
}

// El tamaño calculado sobre el árbol es el del programa que construye regexp: de eso depende que el límite siga donde estaba.
func TestProgramSizeMatchesCompiler(t *testing.T) {
	for _, p := range []string{
		"hola", "(?i)ñandú", `func \w+Handler\(`, `^func (main|nuevo)\(`, `\bTODO\b`, `(?i)\b(?:id)\b`, "a|b|cd", ".*?x.+$", "a?b??",
		`[a-z]+\d{2}`, "a{3,7}", "a{0,4}", "a{2,}", "a{0,}", "a{1}", "a{0}", "(?:ab){2,}", "(ab){0,3}c", `(a*)*`, `(a?){3,}`,
		"(?:)", "(a|)*", `(?:\b)*x`, `[\p{L}_][\p{L}\p{N}_]*`, `[^\x00-\x7F]+`, "(?:a{10}){30}", "a{498}",
	} {
		tree, err := syntax.Parse(p, syntax.Perl)
		if err != nil {
			t.Fatal(p, err)
		}
		prog, err := syntax.Compile(tree.Simplify())
		if err != nil {
			t.Fatal(p, err)
		}
		if got := programSize(tree); got != len(prog.Inst) {
			t.Errorf("%q: calculado %d, compilado %d", p, got, len(prog.Inst))
		}
	}
}

// Las expresiones normales se admiten y coinciden con lo mismo que antes; el límite de tamaño sigue en el mismo sitio.
func TestNormalRegexUnchanged(t *testing.T) {
	const text = "func handleA() { TODO(); x := ñandú_2 }\nvar año = \"中文\" // id 4567"
	for _, c := range []struct {
		pattern string
		want    string
	}{
		{`func (handle[AB])\(`, "func handleA("},
		{`todo|fixme`, "TODO"},
		{`[\p{L}_][\p{L}\p{N}_]*`, "func|handleA|TODO|x|ñandú_2|var|año|中文|id"},
		{`[^\x00-\x7F]+`, "ñ|ú|ñ|中文"},
		{`[\x{4e00}-\x{9fff}]{2}`, "中文"},
		{`[\x{80}-\x{10FFFF}]+[a-z_0-9]*`, "ñand|ú_2|ño|中文"},
		{`\d{2,4}$`, "4567"},
		{`\w+\s*:=\s*\S+`, "x := ñandú_2"},
		{`(?i)VAR\b`, "var"},
	} {
		m, err := Compile(Options{Pattern: c.pattern, Regex: true})
		if err != nil {
			t.Errorf("%q: %v", c.pattern, err)
			continue
		}
		var got []string
		for _, line := range strings.Split(text, "\n") {
			got = append(got, m.Re.FindAllString(line, -1)...)
		}
		if s := strings.Join(got, "|"); s != c.want {
			t.Errorf("%q: %q, esperaba %q", c.pattern, s, c.want)
		}
	}
	if _, err := Compile(Options{Pattern: "a{498}", Regex: true, CaseSensitive: true}); err != nil {
		t.Errorf("500 instrucciones caben: %v", err)
	}
	_, err := Compile(Options{Pattern: "a{499}", Regex: true, CaseSensitive: true})
	wantTooBig(t, "501 instrucciones", err)
	// Como texto literal, lo mismo que se rechaza como expresión se busca tal cual.
	if _, err := Compile(Options{Pattern: hostiles["rangos anchos"]}); err != nil {
		t.Errorf("literal: %v", err)
	}
}

// clipped es la primera coincidencia de una línea como sale de clip.
func clipped(m *Matcher, line string) Line {
	at := m.Re.FindStringIndex(line)
	return clip(line, [][2]int{{at[0], at[1]}})
}

// Una coincidencia enorme (`.+` sobre un archivo de una línea) sale recortada; una normal, entera.
func TestLongMatchIsClipped(t *testing.T) {
	m, err := Compile(Options{Pattern: ".+", Regex: true})
	if err != nil {
		t.Fatal(err)
	}
	for name, line := range map[string]string{"ascii": strings.Repeat("x", 1<<20), "runas": strings.Repeat("中", 1<<18)} {
		l := clipped(m, line)
		if len(l.Text) > maxShownBytes+3 || !l.Cut || !l.CutR || l.CutL {
			t.Errorf("%s: %d bytes, cortes %v %v %v", name, len(l.Text), l.Cut, l.CutL, l.CutR)
		}
		if len(l.Spans) != 1 || l.Spans[0] != [2]int{0, len(l.Text)} {
			t.Errorf("%s: tramos %v", name, l.Spans)
		}
	}
	m, err = Compile(Options{Pattern: "b+", Regex: true})
	if err != nil {
		t.Fatal(err)
	}
	pad := strings.Repeat("a", 1000)
	long := clipped(m, pad+strings.Repeat("b", 5000)+pad)
	if len(long.Text) != maxShownBytes || !long.CutL || !long.CutR || long.Spans[0] != [2]int{lineWindow, maxShownBytes} {
		t.Errorf("en medio: %d bytes, %v", len(long.Text), long.Spans)
	}
	whole := clipped(m, pad+strings.Repeat("b", 200)+pad)
	if len(whole.Text) != 200+2*lineWindow || whole.Spans[0] != [2]int{lineWindow, lineWindow + 200} {
		t.Errorf("una de 200 bytes sale entera: %d bytes, %v", len(whole.Text), whole.Spans)
	}
}

// Los filtros `ruta:` también compilan lo que escribe otra persona; la consulta mide como mucho 2×MaxPattern y va escapada.
func TestWorstPathFilterIsSmall(t *testing.T) {
	for _, p := range []string{strings.Repeat("?", maxWildcards) + strings.Repeat("中", 330), "*" + strings.Repeat("a", 990)} {
		f := Filters{Paths: []string{p}}
		if got := allocated(func() { f.PathFilter() }); got > 2<<20 {
			t.Errorf("preparar el filtro asignó %d KB", got>>10)
		}
	}
}

// optionalChain es `^a?b?c?…[clases]$` con runas todas distintas y fuera de la clase final: lo que el onepass de regexp acepta y
// le cuesta el cuadrado. Entra en MaxPattern y en el tope de instrucciones.
func optionalChain(anchor string) string {
	const tail = `[\p{Lu}\p{Lo}\p{So}\p{Mn}]$`
	var b strings.Builder
	b.WriteString(anchor)
	for r := 'a'; b.Len()+len(tail)+5 <= MaxPattern; r++ {
		if unicode.Is(unicode.Ll, r) {
			b.WriteRune(r)
			b.WriteByte('?')
		}
	}
	return b.String() + tail
}

// Un patrón anclado que sí se admite no puede costar cientos de megas al compilarlo.
func TestAnchoredChainCompilesSmall(t *testing.T) {
	for _, anchor := range []string{"^", `\A`, "(?:^)", "(^)"} {
		p := optionalChain(anchor)
		for _, cs := range []bool{false, true} {
			var m *Matcher
			var err error
			got := allocated(func() { m, err = Compile(Options{Pattern: p, Regex: true, CaseSensitive: cs}) })
			if err != nil {
				t.Fatalf("%s: %v", anchor, err)
			}
			if got > 2<<20 {
				t.Errorf("%s (mayúsculas %v): compilarlo asignó %d MB", anchor, cs, got>>20)
			}
			if !m.Re.MatchString("acΩ") || m.Re.MatchString("caΩ") {
				t.Errorf("%s: no coincide como debe", anchor)
			}
		}
	}
}

// El «(?:)» con el que se compila no cambia coincidencias, grupos ni sus nombres respecto a compilar el patrón tal cual.
func TestNoOnepassKeepsMatchesAndGroups(t *testing.T) {
	lines := []string{"", "abc", "ABC abc", "func main() {", "  func (s *Server) Run()", "aaab", "key=valor; k2=v2", "ñandú ÑANDÚ", "x", "foo.bar", "123-456"}
	for _, p := range []string{
		"abc", "^abc$", `\Aab`, `c\z`, "^a?b?c?x$", `^(\w+)=(\w+)`, `^(?P<clave>\w+)=(?P<valor>\w*);?`, "^abc|^x|bar$", "(?:)^x", "^(a|ab)(c|bcd)?",
		"^a*?b", "(?m)^func", "(?s)^.+$", `^\s*func\s+(?:\([^)]*\)\s*)?(\w+)`, "^", "$", "^$", `\b(\d+)-(\d+)\b`, "(a*)*b", "^(?i)abc", "^ñ(and)ú", `\Qfoo.bar`,
	} {
		for _, cs := range []bool{false, true} {
			expr := p
			if !cs {
				expr = "(?i)" + p
			}
			want := regexp.MustCompile(expr)
			m, err := Compile(Options{Pattern: p, Regex: true, CaseSensitive: cs})
			if err != nil {
				t.Fatalf("%q: %v", p, err)
			}
			if m.Re.NumSubexp() != want.NumSubexp() || !slices.Equal(m.Re.SubexpNames(), want.SubexpNames()) {
				t.Errorf("%q: grupos %q, esperaba %q", p, m.Re.SubexpNames(), want.SubexpNames())
			}
			for _, line := range lines {
				got, exp := m.Re.FindAllStringSubmatchIndex(line, -1), want.FindAllStringSubmatchIndex(line, -1)
				if !reflect.DeepEqual(got, exp) {
					t.Errorf("%q sobre %q: %v, esperaba %v", expr, line, got, exp)
				}
			}
		}
	}
}
