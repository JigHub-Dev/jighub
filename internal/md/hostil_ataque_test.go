//go:build ataque && unix

package md_test

// Ataque al markdown ajeno (y a lo que se pinta por el mismo camino: código, cuadernos, CSV) en un servidor de 768 MB sin swap.
// No corre en la batería normal: hace falta la etiqueta `ataque`. Se lanza con deploy/ensayo/textos-hostiles.sh, que le pone
// además el tope real de memoria.
//
// Cada entrada se prueba por cada camino público en un proceso hijo, así una bomba de memoria o un bucle no tapa lo demás.
// TestAtaqueTextos falla si el hijo cae, si escribe más de ATAQUE_SALIDA_MB (16), si pasa de ATAQUE_MEM_MB (768) o si el
// camino pasa de ATAQUE_PLAZO (3s) a la vez en procesador y en reloj: la carga de la máquina alarga el reloj y el recolector
// en paralelo infla el procesador, y ninguno de los dos solo dice que el texto sea caro. Lo que espera sin gastar lo corta el
// guardián de cuelgues (5 veces el plazo, de reloj). Sus hijos corren con 2 procesadores (GOMAXPROCS), como el servidor.
// Con ATAQUE_MEDIR=1 exige además el plazo de reloj a secas, que solo dice algo en una máquina sin otra carga. Los cuadernos
// tienen 3 veces el plazo.
//
// Para una sola entrada: -test.run 'TestAtaqueTextos/tabla-ancha'.
//
// El ataque a la vez son dos pruebas:
//
//   - TestAtaqueALaVez, lo que protege, sin mirar el reloj: el proceso no cae, la memoria y la salida no pasan de su tope, no
//     sale nada que un navegador ejecute y, pasado el ataque, el documento normal se pinta exactamente como antes. Solo queda
//     un guardián de 90 s por hijo contra cuelgues.
//   - TestAtaqueALaVezVelocidad, cuánto espera el documento normal DURANTE el ataque (no más de 2 s, y pintado). Solo corre con
//     ATAQUE_MEDIR=1 (que textos-hostiles.sh pone) y solo vale en una máquina sin otra carga y del tamaño del servidor:
//     ATAQUE_CPUS=2 bash deploy/ensayo/textos-hostiles.sh -test.run '^TestAtaqueALaVezVelocidad$'

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"math/rand"
	"os"
	"os/exec"
	"runtime"
	"runtime/metrics"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	nethtml "golang.org/x/net/html"

	"jighub/internal/gallery"
	"jighub/internal/highlight"
	"jighub/internal/imgproxy"
	"jighub/internal/md"
	"jighub/internal/notebook"
	"jighub/internal/tabular"
)

const (
	ataqueEnvEntrada = "ATAQUE_ENTRADA"
	ataqueEnvCamino  = "ATAQUE_CAMINO"
	ataqueEnvTam     = "ATAQUE_TAM"
	ataqueEnvVez     = "ATAQUE_VEZ"

	ataqueSalidaMemoria = 86

	ataqueReadme     = 512 << 10 // README, cuerpo más grande que se analiza
	ataqueVersion    = 100_000   // notas de una versión
	ataqueComentario = 40 << 10  // comentario o descripción
)

var ataqueTamanos = []struct {
	nombre string
	n      int
}{{"comentario", ataqueComentario}, {"version", ataqueVersion}, {"readme", ataqueReadme}}

type ataqueEntrada struct {
	nombre string
	gen    func(n int) []byte
}

type ataqueCamino struct {
	nombre string
	f      func(src []byte) int // devuelve los bytes que produjo
}

func ataqueNum(env string, def int) int {
	if v, err := strconv.Atoi(os.Getenv(env)); err == nil && v > 0 {
		return v
	}
	return def
}

func ataquePlazo() time.Duration {
	if d, err := time.ParseDuration(os.Getenv("ATAQUE_PLAZO")); err == nil && d > 0 {
		return d
	}
	return 3 * time.Second
}

// ataqueMidiendo dice si se pidió medir la velocidad, además de comprobar lo que protege.
func ataqueMidiendo() bool { return os.Getenv("ATAQUE_MEDIR") == "1" }

// ataqueCPU es el procesador que lleva gastado el proceso entero, con todos sus hilos.
func ataqueCPU() time.Duration {
	var u syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &u); err != nil {
		panic(err)
	}
	return time.Duration(u.Utime.Nano() + u.Stime.Nano())
}

// ---------- generadores ----------

// rep repite s hasta ocupar como mucho n bytes.
func rep(s string, n int) string {
	if n <= 0 {
		return ""
	}
	return strings.Repeat(s, n/len(s))
}

// ataqueRef es una definición enorme usada miles de veces: 2 delimiters por uso, justo por debajo de los 20 000.
func ataqueRef(uso, abre, relleno, cierra string) func(int) []byte {
	return func(n int) []byte {
		usos := min(9999, n/len(uso)/2)
		largo := n - usos*len(uso) - len(abre) - len(cierra) - 2
		return []byte(abre + rep(relleno, largo) + cierra + "\n\n" + strings.Repeat(uso, usos))
	}
}

// ataqueTablaFF: un \f en la fila separadora la esconde del recuento de columnas y goldmark la acepta igual.
func ataqueTablaFF(n int) []byte {
	cols := min(n/10, 4000)
	cab := strings.Repeat("a|", cols)
	sep := "-|-\f|" + strings.Repeat("-|", cols-2)
	return []byte(cab + "\n" + sep + "\n" + rep("a\n", n-len(cab)-len(sep)-2))
}

func ataqueTablaTope(n int) []byte {
	const cols = 100
	cab := strings.Repeat("a|", cols)
	sep := strings.Repeat("-|", cols)
	filas := min(980, (n-len(cab)-len(sep))/2-2)
	return []byte(cab + "\n" + sep + "\n" + strings.Repeat("a\n", filas))
}

// ataqueTablaEscapadas: cada celda con `\|` dentro de código hace que la extensión de tablas recorra todas las demás.
func ataqueTablaEscapadas(n int) []byte {
	filas := min(9900, n/50)
	k := max(1, (n/filas-3)/2)
	return []byte("a|b\n-|-\n" + strings.Repeat("`"+strings.Repeat(`\|`, k)+"`\n", filas))
}

// ataqueHondo anida de 50 en 50 niveles de lista con sangría y luego llena de renglones vacíos: cada renglón recorre todos.
func ataqueHondo(hoja string) func(int) []byte {
	return func(n int) []byte {
		var b strings.Builder
		for i := 0; ; i++ {
			l := strings.Repeat(" ", 100*i) + strings.Repeat("- ", 50) + hoja + "\n"
			if b.Len()+len(l) > n/5 {
				break
			}
			b.WriteString(l)
		}
		b.WriteString(strings.Repeat("\n", n-b.Len()-2))
		b.WriteString("x\n")
		return []byte(b.String())
	}
}

func ataqueLineas(linea string) func(int) []byte {
	return func(n int) []byte { return []byte(rep(linea, n)) }
}

func ataqueCorchetesHondos(n int) []byte {
	k := min(998, n/8)
	return []byte(strings.Repeat("[", k) + "\n" + rep("a\n", n-2*k-1) + strings.Repeat("]", k))
}

// ataqueCorchetesPrincipio: cada `]` busca su etiqueta recorriendo los renglones del párrafo desde el final.
func ataqueCorchetesPrincipio(n int) []byte {
	usos := min(9999, n/12)
	return []byte(strings.Repeat("[a]", usos) + "\n" + rep("b\n", n-3*usos-1))
}

// ataqueDefiniciones: quitar cada definición del párrafo copia todos los renglones que quedan.
func ataqueDefiniciones(n int) []byte {
	usos := min(9999, n/48)
	return []byte(strings.Repeat("[a]:u\n", usos) + rep("b\n", n-6*usos))
}

// ataqueComillas: tiras de ` de largos distintos, sin pareja: cada una recorre el párrafo entero creando nodos.
func ataqueComillas(n int) []byte {
	var b strings.Builder
	suma := 0
	for i := 1; suma+i <= min(19_999, n/4); i++ {
		b.WriteString(strings.Repeat("`", i) + " x ")
		suma += i
	}
	b.WriteByte('\n')
	b.WriteString(rep("a\n", n-b.Len()))
	return []byte(b.String())
}

func ataqueEnfasisSinPareja(n int) []byte {
	m := min(9999, n/6)
	return []byte(strings.Repeat("*a ", m) + strings.Repeat("a_ ", m))
}

func ataqueEnfasisAnidado(n int) []byte {
	m := min(9999, n/2-1)
	return []byte(strings.Repeat("*", m) + "a" + strings.Repeat("*", m))
}

func ataqueUnicos(format string) func(int) []byte {
	return func(n int) []byte {
		var b strings.Builder
		for i := 1; ; i++ {
			s := fmt.Sprintf(format, i)
			if b.Len()+len(s) > n {
				return []byte(b.String())
			}
			b.WriteString(s)
		}
	}
}

func ataqueFormulas(n int) []byte {
	var b strings.Builder
	for i := 0; i < 400; i++ {
		s := fmt.Sprintf("$$\\begin{matrix}%s%d\\end{matrix}$$\n\n", strings.Repeat("a&", 40), i)
		if b.Len()+len(s) > n {
			break
		}
		b.WriteString(s)
	}
	return []byte(b.String())
}

func ataqueFormulasMacro(n int) []byte {
	var b strings.Builder
	for i := 0; i < 400; i++ {
		s := fmt.Sprintf("$$\\def\\a{\\sqrt{\\frac{x}{y}}}\\def\\b{\\a\\a\\a\\a\\a\\a\\a\\a}\\b\\b\\b\\b\\b\\b\\b\\b\\b\\b\\b\\b\\b\\b\\b\\b\\b\\b\\b\\b %d$$\n\n", i)
		if b.Len()+len(s) > n {
			break
		}
		b.WriteString(s)
	}
	return []byte(b.String())
}

var ataqueCodigoHostil = []string{`"`, `'`, "(", "[", "{", "/*", "<a ", `\`, "${", "#{", "<<EOF\n", "`", "a ", "<!--", "*_", "%(", "=begin\n"}

var ataqueLenguajes = []string{"js", "ts", "py", "rb", "html", "md", "pl", "yaml", "php", "sh", "go", "rs", "java", "css", "xml", "sql", "json", "tex", "hs", "swift"}

// ataqueDelimitadores cuenta los caracteres que cuentan para maxDelimiters.
func ataqueDelimitadores(s string) int {
	n := 0
	for _, c := range s {
		if strings.ContainsRune("[]*_~<`$(", c) {
			n++
		}
	}
	return n
}

// ataqueHasta limita el tamaño de un generador para que el texto quede por debajo de los topes y sí se analice.
func ataqueHasta(max int, gen func(int) []byte) func(int) []byte {
	return func(n int) []byte { return gen(min(n, max)) }
}

// ataqueBloques es markdown con muchos bloques de código de lenguajes distintos, cada uno con una entrada que hace retroceder.
func ataqueBloques(n int) []byte {
	var b strings.Builder
	for i, l := range ataqueLenguajes {
		c := ataqueCodigoHostil[i%len(ataqueCodigoHostil)]
		trozo := n/len(ataqueLenguajes) - 20
		if d := ataqueDelimitadores(c); d > 0 { // que el documento entero no pase de los 20 000
			trozo = min(trozo, 900/d*len(c))
		}
		b.WriteString("~~~" + l + "\n" + rep(c, trozo) + "\n~~~\n")
	}
	return []byte(b.String())
}

func ataqueAzar(n int) []byte {
	n = min(n, 60_000) // más líneas y lo rechaza el recuento de celdas
	quedan := map[string]int{"[^a]": 450, ":::details\n": 150}
	r := rand.New(rand.NewSource(1))
	piezas := []string{"a", " ", "\n", "\n\n", "[", "]", "(", ")", "*", "_", "~", "`", "$", "<", ">", "!", "#", "@", ":", "|", "-", "\\", `"`, "&", "\f", "\t", "1.", "http://", "www.", "[^a]", ":::details\n"}
	var b strings.Builder
	delim := 0
	for b.Len() < n-16 {
		p := piezas[r.Intn(len(piezas))]
		if q, ok := quedan[p]; ok {
			if q == 0 {
				continue
			}
			quedan[p] = q - 1
		}
		if strings.ContainsAny(p, "[]*_~<`$(") {
			if delim += len(p); delim > 19_990 {
				p = "a"
			}
		}
		b.WriteString(p)
	}
	return []byte(b.String())
}

var ataqueEntradas = []ataqueEntrada{
	{"ref-titulo", ataqueRef("[a]", `[a]: /x '`, `"`, `'`)},
	{"ref-destino-amp", ataqueRef("[a]", "[a]: /", "&", "")},
	{"ref-destino-unicode", ataqueRef("[a]", "[a]: /", "é", "")},
	{"ref-absoluta", ataqueRef("[a]", "[a]: http://x.test/", "é", "")},
	{"ref-imagen", ataqueRef("![a]", `[a]: /x '`, `"`, `'`)},
	{"ref-imagen-relativa", ataqueRef("![a]", "[a]: ", "é", "")},
	{"notas-al-pie", func(n int) []byte {
		return []byte(strings.Repeat("x[^a] ", min(499, n/12)) + "\n\n[^a]: " + rep("y ", n-6*min(499, n/12)-8))
	}},
	{"notas-distintas", ataqueHasta(4_500, ataqueUnicos("x[^%[1]d]\n\n[^%[1]d]: y\n\n"))},
	{"tabla-ancha-ff", ataqueTablaFF},
	{"tabla-al-tope", ataqueTablaTope},
	{"tabla-escapadas", ataqueTablaEscapadas},
	{"listas-hondas", ataqueHondo("a")},
	{"desplegables-hondos", ataqueHondo(":::details x")},
	{"citas-50", ataqueLineas(strings.Repeat("> ", 50) + "a\n")},
	{"listas-50", ataqueLineas(strings.Repeat("- ", 50) + "a\n")},
	{"listas-numeradas-50", ataqueLineas(strings.Repeat("1. ", 50) + "a\n")},
	{"desplegables-en-lista", ataqueLineas("- :::details x\n")},
	{"desplegables-sin-cerrar", func(n int) []byte { return []byte(strings.Repeat(":::details\n", 200) + rep("a\n\n", n-2200)) }},
	{"enfasis-sin-pareja", ataqueEnfasisSinPareja},
	{"enfasis-anidado", ataqueEnfasisAnidado},
	{"tachado", func(n int) []byte { return []byte(rep("~~a ", min(n, 39_000))) }},
	{"corchetes-abiertos", func(n int) []byte { return []byte(strings.Repeat("[", min(n-1, 19_999)) + "a") }},
	{"imagenes-abiertas", func(n int) []byte { return []byte(rep("![", min(n-1, 39_998)) + "a") }},
	{"corchetes-hondos", ataqueCorchetesHondos},
	{"corchetes-al-principio", ataqueCorchetesPrincipio},
	{"definiciones-en-cadena", ataqueDefiniciones},
	{"comillas-invertidas", ataqueComillas},
	{"enlaces-sin-cerrar", func(n int) []byte { return []byte(rep(`[a](/u "`, min(n, 53_000))) }},
	{"etiquetas-sueltas", ataqueHasta(139_000, ataqueLineas("<a b=c "))},
	{"autoenlaces-www", ataqueLineas("www.a.co ")},
	{"autoenlaces-http", ataqueLineas("http://a.co/x) ")},
	{"autoenlaces-angulares", func(n int) []byte { return []byte(rep("<http://a.co> ", min(n, 270_000))) }},
	{"correos", ataqueLineas("a@b.co ")},
	{"menciones", ataqueLineas("@ana ")},
	{"referencias-issue", ataqueUnicos("#%d ")},
	{"referencias-cambio", ataqueUnicos("p@%d ")},
	{"referencias-repetidas", ataqueLineas("o/p#1 ")},
	{"urls-propias", ataqueLineas("https://jighub.test/o/p/issues/1 ")},
	{"emoji", ataqueLineas(":x: ")},
	{"formulas-matrices", ataqueFormulas},
	{"formulas-macros", ataqueFormulasMacro},
	{"dolares-sin-cerrar", func(n int) []byte { return []byte(rep("$a ", min(n, 59_000))) }},
	{"bloques-dolar", func(n int) []byte { return []byte(rep("$$\n", min(n, 30_000)) + rep("a\n", n-30_000)) }},
	{"diagramas", func(n int) []byte { return []byte(rep("~~~mermaid\ngraph TD; A-->B\n~~~\n", min(n, 100_000))) }},
	{"codigo-hostil", ataqueBloques},
	{"sugerencias", func(n int) []byte { return []byte(rep("~~~suggestion\n<&\"'>\n~~~\n", min(n, 60_000))) }},
	{"tareas-muchas", func(n int) []byte { return []byte(rep("- [ ] a\n", min(n, 79_000))) }},
	{"tareas-largas", func(n int) []byte { return []byte("- [ ] " + rep(":x: ", n-6)) }},
	{"encabezados", ataqueLineas("# a\n")},
	{"alertas", ataqueHasta(140_000, ataqueLineas("> [!NOTE]\n> a\n\n"))},
	{"comillas-html", ataqueHasta(99_000, ataqueLineas(`"<&> `))},
	{"barras", ataqueLineas(`\\\\#1 `)},
	{"azar", ataqueAzar},
}

// ---------- caminos ----------

type ataqueLinker struct{ titulo string }

func (l ataqueLinker) Land(p string, n uint64) (string, string, bool) {
	return "/o/p/cambio/" + strconv.FormatUint(n, 10), l.titulo, true
}
func (l ataqueLinker) Item(p string, n uint64) (string, string, bool) {
	return "/o/p/issues/" + strconv.FormatUint(n, 10), l.titulo, true
}
func (l ataqueLinker) Mention(n string) (string, bool) { return "/u/" + n, true }
func (l ataqueLinker) Local() (string, string)         { return "o", "p" }

var ataqueTitulos = ataqueLinker{titulo: strings.Repeat("título ", 28)}

func ataqueMontar() {
	md.SetImageProxy(imgproxy.New([]byte("ataque"), false).URL)
	md.SetOrigin("https://jighub.test")
}

func ataqueDebe(s string, err error) int {
	if err != nil {
		return 0
	}
	return len(s)
}

var ataqueRelativo = md.Options{Dir: "docs", FileBase: "/o/p/archivo/@1", RawBase: "/o/p/crudo/@1"}

var ataqueHTML = md.HTMLOptions{Dir: "docs", FileBase: "/o/p/archivo/@1", RawBase: "/o/p/crudo/@1"}

// ataqueRicas son las opciones de una conversación, con casillas y sugerencias.
func ataqueRicas() md.RichOptions {
	return md.RichOptions{
		IDPrefix: "c-1-",
		Tasks:    &md.TaskForm{ID: "tarea-1", Action: "/o/p/comentarios/1/tarea", Rev: 1},
		Suggest:  &md.Suggest{Path: "a/b.go", Line: 3, Original: strings.Repeat(`"`, 380), Apply: "/o/p/aplicar"},
	}
}

var ataqueCaminos = []ataqueCamino{
	{"Render", func(s []byte) int { return ataqueDebe(md.Render(context.Background(), s)) }},
	{"RenderWith", func(s []byte) int { return ataqueDebe(md.RenderWith(s, ataqueRelativo)) }},
	{"RenderReadme", func(s []byte) int {
		out, err := md.RenderReadme(s, ataqueHTML)
		if err != nil {
			return 0
		}
		return len(md.ForTheme(md.CopyButtons(out), "oscuro"))
	}},
	{"RenderRich", func(s []byte) int { return ataqueDebe(md.RenderRich(s, ataqueTitulos)) }},
	{"RenderRichWith", func(s []byte) int {
		return ataqueDebe(md.RenderRichWith(s, ataqueTitulos, ataqueRicas()))
	}},
	{"Tokens", func(s []byte) int {
		n := 0
		for _, t := range leidas(s) {
			n += len(t.Raw) + len(t.Key())
		}
		return n
	}},
	{"Neutralize", func(s []byte) int { return len(primero(md.Neutralize(context.Background(), string(s)))) }},
	{"Qualify", func(s []byte) int { return len(primero(md.Qualify(context.Background(), string(s), "proyecto"))) }},
	{"Tasks", func(s []byte) int { return primero(md.Tasks(context.Background(), s)).Total }},
	{"ToggleTask", func(s []byte) int { return ataqueSinTarea(md.ToggleTask(context.Background(), string(s), 1)) }},
	{"SuggestionBlocks", func(s []byte) int {
		n := 0
		for _, b := range primero(md.SuggestionBlocks(context.Background(), s)) {
			for _, l := range b {
				n += len(l)
			}
		}
		return n
	}},
	{"Excerpt", func(s []byte) int { return len(md.Excerpt(string(s), 280)) }},
	{"Galeria", func(s []byte) int {
		a, b, _ := gallery.FromReadme(context.Background(), "docs", s, func(string) ([]byte, error) { return nil, errors.New("no está") })
		return len(a) + len(b)
	}},
}

func ataqueSinTarea(s string, err error) int {
	if err != nil {
		return 0
	}
	return len(s)
}

// ---------- código, tablas y cuadernos ----------

func ataqueResaltado(r highlight.Result) int {
	n := 0
	for _, l := range r.Lines {
		n += len(l)
	}
	return n
}

var ataqueEntradasCodigo = func() []ataqueEntrada {
	var out []ataqueEntrada
	for i, c := range ataqueCodigoHostil {
		out = append(out, ataqueEntrada{fmt.Sprintf("codigo-%02d", i), func(n int) []byte { return []byte(rep(c, n)) }})
	}
	return append(out,
		ataqueEntrada{"codigo-una-comilla", func(n int) []byte { return []byte(rep("a ", n-1) + `"`) }},
		ataqueEntrada{"codigo-renglones", func(n int) []byte { return []byte(strings.Repeat("\n", n)) }},
	)
}()

var ataqueCaminosCodigo = func() []ataqueCamino {
	var out []ataqueCamino
	for _, ext := range ataqueLenguajes {
		out = append(out, ataqueCamino{"Lines-" + ext, func(s []byte) int { return ataqueResaltado(highlight.Lines(context.Background(), "x."+ext, s)) }})
	}
	return append(out,
		ataqueCamino{"Lines-sin-nombre", func(s []byte) int { return ataqueResaltado(highlight.Lines(context.Background(), "LEEME", s)) }},
		ataqueCamino{"ByLanguage-markdown", func(s []byte) int { return ataqueResaltado(highlight.ByLanguage("markdown", s)) }},
		ataqueCamino{"LinesLang-nombres", func(s []byte) int {
			r := highlight.LinesLang(context.Background(), "python", s)
			conocidos := map[string]bool{}
			for _, n := range highlight.NameTokens(r.Lines) {
				conocidos[n] = true
			}
			lineas, _ := highlight.LinkNames(r.Lines, conocidos, func(n string) string { return "/o/p/buscar?q=" + n })
			return ataqueResaltado(highlight.Result{Lines: lineas})
		}},
	)
}()

var ataqueEntradasTabla = []ataqueEntrada{
	{"csv-mil-por-mil", func(n int) []byte { return []byte(rep(strings.Repeat(",", 999)+"\n", min(2*n, 999_000))) }},
	{"csv-ancha-y-larga", func(n int) []byte {
		return []byte(strings.Repeat(",", min(n/2, 999)) + "\n" + rep("a\n", min(n, 1996)))
	}},
	{"csv-comillas", func(n int) []byte { return []byte(rep("a,\"b\nc,", n)) }},
	{"csv-celdas", func(n int) []byte { return []byte(rep("\""+strings.Repeat("&\n", 200)+"\",a\n", n)) }},
}

var ataqueCaminosTabla = []ataqueCamino{{"tabular.Parse", func(s []byte) int {
	t, err := tabular.Parse(s, 0)
	if err != nil {
		return 0
	}
	// La página pinta mil filas, con todas sus columnas.
	n := 0
	for _, fila := range t.Rows[:min(len(t.Rows), 1000)] {
		for _, c := range fila {
			n += len("<td></td>") + len(html.EscapeString(c[:min(len(c), 1000)]))
		}
	}
	return n
}}}

// ataqueCuaderno arma un .ipynb de celdas iguales sin pasar de los 8 MiB que la web acepta.
func ataqueCuaderno(celdas int, tipo string, fuente []byte) []byte {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(string(fuente))
	celda := `{"cell_type":"` + tipo + `","source":` + strings.TrimSpace(b.String()) + `,"outputs":[]}`
	celdas = max(1, min(celdas, (8<<20-200)/(len(celda)+1)))
	return []byte(`{"nbformat":4,"nbformat_minor":5,"metadata":{"language_info":{"name":"python"}},"cells":[` +
		strings.Repeat(celda+",", celdas-1) + celda + `]}`)
}

var ataqueEntradasCuaderno = []ataqueEntrada{
	{"cuaderno-referencias", func(n int) []byte {
		return ataqueCuaderno(400, "markdown", ataqueRef("[a]", `[a]: /x '`, `"`, `'`)(20<<10))
	}},
	{"cuaderno-relativas", func(n int) []byte {
		return ataqueCuaderno(400, "markdown", ataqueRef("![a]", "[a]: ", "é", "")(20<<10))
	}},
	{"cuaderno-tabla", func(n int) []byte { return ataqueCuaderno(400, "markdown", ataqueTablaFF(20<<10)) }},
	{"cuaderno-al-tope", func(n int) []byte { return ataqueCuaderno(400, "markdown", ataqueTablaTope(20<<10)) }},
	{"cuaderno-codigo", func(n int) []byte { return ataqueCuaderno(400, "code", []byte(rep(`"""a `, 20<<10))) }},
}

var ataqueCaminosCuaderno = []ataqueCamino{{"cuaderno", func(s []byte) int {
	nb, err := notebook.Parse(s)
	if err != nil {
		return 0
	}
	var pagina []string // la web guarda el HTML de todas las celdas (y lo memoriza)
	var gastado time.Duration
	for _, c := range nb.Cells {
		if c.Type == "markdown" {
			out, err := md.RenderWith([]byte(c.Source), ataqueRelativo)
			if err == nil {
				pagina = append(pagina, out)
			}
			continue
		}
		lang := nb.Lang
		if gastado >= 3*time.Second {
			lang = ""
		}
		t0 := time.Now()
		pagina = append(pagina, strings.Join(highlight.LinesLang(context.Background(), lang, []byte(c.Source)).Lines, "\n"))
		gastado += time.Since(t0)
	}
	n := 0
	for _, p := range pagina {
		n += len(p)
	}
	return n
}}}

// ---------- familias ----------

type ataqueFamilia struct {
	entradas []ataqueEntrada
	caminos  []ataqueCamino
	tamanos  []string // vacío: todos
	plazo    int      // veces ATAQUE_PLAZO
}

var ataqueFamilias = []ataqueFamilia{
	{entradas: ataqueEntradas, caminos: ataqueCaminos, plazo: 1},
	{entradas: ataqueEntradasCodigo, caminos: ataqueCaminosCodigo, tamanos: []string{"readme"}, plazo: 1},
	{entradas: ataqueEntradasTabla, caminos: ataqueCaminosTabla, tamanos: []string{"readme"}, plazo: 1},
	// Un cuaderno son hasta 400 documentos: su plazo es mayor.
	{entradas: ataqueEntradasCuaderno, caminos: ataqueCaminosCuaderno, tamanos: []string{"readme"}, plazo: 3},
}

func ataqueBuscar(entrada, camino string) (ataqueEntrada, ataqueCamino, bool) {
	for _, f := range ataqueFamilias {
		for _, e := range f.entradas {
			if e.nombre != entrada {
				continue
			}
			for _, c := range f.caminos {
				if c.nombre == camino {
					return e, c, true
				}
			}
			return e, ataqueCamino{}, camino == ""
		}
	}
	return ataqueEntrada{}, ataqueCamino{}, false
}

// ---------- el hijo ----------

// ataqueVigila mata el proceso si la memoria que tiene pedida al sistema pasa del tope (donde no hay cgroup que lo haga).
func ataqueVigila() {
	tope := uint64(ataqueNum("ATAQUE_MEM_MB", 768)) << 20
	go func() {
		m := []metrics.Sample{{Name: "/memory/classes/total:bytes"}, {Name: "/memory/classes/heap/released:bytes"}}
		for {
			metrics.Read(m)
			if usado := m[0].Value.Uint64() - m[1].Value.Uint64(); usado > tope {
				fmt.Printf("ATAQUE memoria=%d\n", usado>>20)
				os.Exit(ataqueSalidaMemoria)
			}
			time.Sleep(2 * time.Millisecond)
		}
	}()
}

// TestAtaqueHijo es el proceso que hace el trabajo; sin las variables de entorno no hace nada.
func TestAtaqueHijo(t *testing.T) {
	nombre := os.Getenv(ataqueEnvEntrada)
	if nombre == "" {
		t.Skip("solo lo lanza TestAtaqueTextos")
	}
	ataqueVigila()
	ataqueMontar()
	n := ataqueNum(ataqueEnvTam, ataqueReadme)
	if vez := os.Getenv(ataqueEnvVez); vez != "" {
		ataqueHijoALaVez(t, nombre, n, vez == ataqueVezMedir)
		return
	}
	e, c, ok := ataqueBuscar(nombre, os.Getenv(ataqueEnvCamino))
	if !ok {
		t.Fatalf("no existe %s / %s", nombre, os.Getenv(ataqueEnvCamino))
	}
	src := e.gen(n)
	costoso := md.TooCostly(src)
	fmt.Printf("ATAQUE entrada=%d costoso=%v\n", len(src), costoso)
	t0, cpu0 := time.Now(), ataqueCPU()
	salida := c.f(src)
	cpu := ataqueCPU() - cpu0
	fmt.Printf("ATAQUE ms=%d cpu=%d salida=%d\n", time.Since(t0).Milliseconds(), cpu.Milliseconds(), salida)
}

const ataqueNormal = "# Título\n\nUn **párrafo** con [un enlace](https://example.com), @ana y #7.\n\n- [ ] una\n- [x] dos\n\n| a | b |\n|---|---|\n| 1 | 2 |\n\n```go\nfunc main() {}\n```\n"

// ataqueInyeccion es HTML y direcciones que un navegador ejecutaría. Solo va en TestAtaqueALaVez, que mira lo que sale.
const ataqueInyeccion = "<script>alert(1)</script>\n\n<img src=x onerror=alert(1)>\n\n<iframe src=//mal></iframe>\n\n" +
	"[x](javascript:alert(1)) ![y](javascript:alert(1)) [z](data:text/html;base64,AAAA) <javascript:alert(1)>\n\n" +
	"```go\n</code></pre><script>alert(1)</script>\n```\n\n:::details \"><img src=x onerror=alert(1)>\n<svg onload=alert(1)>\n:::\n"

// ataqueEjecutable dice qué hay en el HTML que un navegador ejecutaría; vacío si nada.
func ataqueEjecutable(out string) string {
	z := nethtml.NewTokenizer(strings.NewReader(out))
	for {
		switch z.Next() {
		case nethtml.ErrorToken:
			return ""
		case nethtml.StartTagToken, nethtml.SelfClosingTagToken:
			e := z.Token()
			switch e.Data {
			case "script", "iframe", "frame", "object", "embed", "applet", "base", "meta", "link", "style":
				return "<" + e.Data + ">"
			}
			for _, a := range e.Attr {
				if strings.HasPrefix(a.Key, "on") || a.Key == "srcdoc" {
					return "<" + e.Data + " " + a.Key + ">"
				}
				switch a.Key {
				case "href", "src", "action", "formaction", "xlink:href", "poster", "data", "background":
					v := strings.ToLower(strings.Map(func(r rune) rune {
						if r <= ' ' {
							return -1
						}
						return r
					}, a.Val))
					for _, esquema := range []string{"javascript:", "vbscript:", "data:"} {
						if strings.HasPrefix(v, esquema) {
							return "<" + e.Data + " " + a.Key + "=" + esquema + ">"
						}
					}
				}
			}
		}
	}
}

// ataqueCaminosALaVez son los de ataqueCaminos que se atacan a la vez, pero dan lo que sacaron, también si fue texto plano.
var ataqueCaminosALaVez = []func(src []byte) string{
	func(s []byte) string { return primero(md.Render(context.Background(), s)) },
	func(s []byte) string {
		return md.ForTheme(md.CopyButtons(primero(md.RenderReadme(s, ataqueHTML))), "oscuro")
	},
	func(s []byte) string { return primero(md.RenderRichWith(s, ataqueTitulos, ataqueRicas())) },
	func(s []byte) string { leidas(s); return "" },
}

// ataquePintaNormal pinta el documento normal por los tres caminos de página y saca sus referencias; dice qué salió mal.
func ataquePintaNormal() (salidas []string, fallo string) {
	for _, c := range []struct {
		nombre string
		f      func() (string, error)
	}{
		{"Render", func() (string, error) { return md.Render(context.Background(), []byte(ataqueNormal)) }},
		{"RenderRich", func() (string, error) { return md.RenderRich([]byte(ataqueNormal), ataqueTitulos) }},
		{"RenderReadme", func() (string, error) { return md.RenderReadme([]byte(ataqueNormal), ataqueHTML) }},
	} {
		out, err := c.f()
		if err != nil || !strings.Contains(out, "<strong>párrafo</strong>") {
			return nil, c.nombre + " no lo pintó (servidor ocupado o error)"
		}
		salidas = append(salidas, out)
	}
	refs := leidas([]byte(ataqueNormal))
	if len(refs) != 2 {
		return nil, "Tokens no encontró las referencias"
	}
	return append(salidas, refs[0].Key()+" "+refs[1].Key()), ""
}

// ataqueNormalSinAtaque repite el pintado normal hasta que vale: justo después del ataque puede quedar algún resaltado
// abandonado que aún no soltó su hueco.
func ataqueNormalSinAtaque(vale func([]string) string) (salidas []string, fallo string) {
	for range 5 {
		salidas, fallo = ataquePintaNormal()
		if fallo == "" {
			fallo = vale(salidas)
		}
		if fallo == "" {
			return salidas, ""
		}
		time.Sleep(200 * time.Millisecond)
	}
	return salidas, fallo
}

// ataqueNormalEntero exige cada parte del documento normal en las tres páginas, y el código en color en las que lo colorean
// (todas menos la de Render).
func ataqueNormalEntero(salidas []string) string {
	for i, out := range salidas[:3] {
		for _, trozo := range []string{"Título</h2>", "<strong>párrafo</strong>", `href="https://example.com"`, `type="checkbox"`, "<td>1</td>", "main"} {
			if !strings.Contains(out, trozo) {
				return fmt.Sprintf("la página %d salió sin %s", i, trozo)
			}
		}
		if i > 0 && !strings.Contains(out, `<span class="hl-kd">func</span>`) {
			return fmt.Sprintf("la página %d salió con el código sin color", i)
		}
		if mal := ataqueEjecutable(out); mal != "" {
			return fmt.Sprintf("la página %d lleva %s", i, mal)
		}
	}
	return ""
}

// ataqueHijoALaVez pinta ocho textos hostiles a la vez mientras otra goroutine pinta uno normal. Con medir anota cuánto esperó
// el normal; sin medir, comprueba lo que sale y que después el normal se pinta igual que antes.
func ataqueHijoALaVez(t *testing.T, nombre string, n int, medir bool) {
	var textos [][]byte
	switch nombre {
	case "mezcla":
		for i, e := range ataqueEntradas {
			textos = append(textos, e.gen(ataqueTamanos[i%len(ataqueTamanos)].n))
		}
		if !medir {
			textos = append(textos, []byte(ataqueInyeccion))
		}
	case "inyeccion":
		textos = [][]byte{[]byte(ataqueInyeccion)}
	default:
		e, _, ok := ataqueBuscar(nombre, "")
		if !ok {
			t.Fatalf("no existe %s", nombre)
		}
		textos = [][]byte{e.gen(n)}
	}
	var antes []string
	if !medir {
		var fallo string
		if antes, fallo = ataqueNormalSinAtaque(ataqueNormalEntero); fallo != "" {
			fmt.Printf("ATAQUE normal=antes del ataque, %s\n", fallo)
			t.FailNow()
		}
	}
	const obreros = 8
	caminos := ataqueCaminosALaVez
	trabajos := make(chan int)
	var mayor atomic.Int64
	var ejecutable atomic.Value
	var wg sync.WaitGroup
	for range obreros {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range trabajos {
				out := caminos[i%len(caminos)](textos[i/len(caminos)%len(textos)])
				for v := mayor.Load(); int64(len(out)) > v && !mayor.CompareAndSwap(v, int64(len(out))); v = mayor.Load() {
				}
				if !medir {
					if mal := ataqueEjecutable(out); mal != "" {
						ejecutable.Store(mal)
					}
				}
			}
		}()
	}
	fin := make(chan struct{})
	var peor time.Duration
	var durante string
	listo := make(chan struct{})
	go func() {
		defer close(listo)
		for {
			t0 := time.Now()
			if _, f := ataquePintaNormal(); f != "" {
				durante = f
			}
			peor = max(peor, time.Since(t0))
			select {
			case <-fin:
				return
			case <-time.After(50 * time.Millisecond):
			}
		}
	}()
	total := obreros * 4
	if nombre == "mezcla" {
		total = len(textos) * len(caminos)
	}
	for i := range total {
		trabajos <- i
	}
	close(trabajos)
	wg.Wait()
	close(fin)
	<-listo
	fmt.Printf("ATAQUE ms=%d salida=%d goroutines=%d\n", peor.Milliseconds(), mayor.Load(), runtime.NumGoroutine())
	var fallo string
	switch mal, hay := ejecutable.Load().(string); {
	case medir:
		if durante != "" {
			fallo = "durante el ataque, " + durante
		}
	case hay:
		fallo = "salió del texto ajeno " + mal
	default:
		_, fallo = ataqueNormalSinAtaque(func(despues []string) string {
			for i := range antes {
				if despues[i] != antes[i] {
					return fmt.Sprintf("pasado el ataque, la salida %d no es la de antes", i)
				}
			}
			return ""
		})
	}
	if fallo != "" {
		fmt.Printf("ATAQUE normal=%s\n", fallo)
		t.Fail()
	}
}

// ---------- el padre ----------

type ataqueResultado struct {
	ms, cpu        int // de reloj y de procesador
	salida, picoMB int
	motivo         string // vacío: todo en orden salvo lo que digan las cifras
	costoso        bool
}

func ataqueLanzar(t *testing.T, espera time.Duration, env ...string) ataqueResultado {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), espera)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestAtaqueHijo$", "-test.v", "-test.timeout=0")
	cmd.Env = os.Environ()
	if os.Getenv("GOMEMLIMIT") == "" {
		cmd.Env = append(cmd.Env, "GOMEMLIMIT=500MiB") // como el servicio en producción
	}
	cmd.Env = append(cmd.Env, env...)
	out, err := cmd.CombinedOutput()
	r := ataqueResultado{}
	if cmd.ProcessState != nil {
		if u, ok := cmd.ProcessState.SysUsage().(*syscall.Rusage); ok {
			pico := int64(u.Maxrss) // KiB en Linux, bytes en macOS
			if runtime.GOOS == "darwin" {
				pico >>= 10
			}
			r.picoMB = int(pico >> 10)
		}
	}
	for _, l := range strings.Split(string(out), "\n") {
		rest, ok := strings.CutPrefix(l, "ATAQUE ")
		if !ok {
			continue
		}
		if f, ok := strings.CutPrefix(rest, "normal="); ok {
			r.motivo = "documento normal: " + f
			continue
		}
		for _, kv := range strings.Fields(rest) {
			k, v, _ := strings.Cut(kv, "=")
			x, _ := strconv.Atoi(v)
			switch k {
			case "ms":
				r.ms = x
			case "cpu":
				r.cpu = x
			case "salida":
				r.salida = x
			case "costoso":
				r.costoso = v == "true"
			}
		}
	}
	var salida *exec.ExitError
	switch {
	case ctx.Err() != nil:
		r.motivo = strings.TrimSpace(fmt.Sprintf("no terminó en %s %s", espera, r.motivo))
	case errors.As(err, &salida) && salida.ExitCode() == ataqueSalidaMemoria:
		r.motivo = "pasó del tope de memoria"
	case errors.As(err, &salida) && salida.ExitCode() == -1:
		r.motivo = "muerto por señal (tope de memoria del sistema): " + salida.String()
	case err != nil && r.motivo == "":
		r.motivo = "se cayó: " + string(out[:min(len(out), 1500)])
	}
	return r
}

// ataqueJuzgar comprueba cada tope por separado, para que uno no tape a otro; un tope de tiempo a cero no se mira. El de
// procesador pide que también el reloj lo pase (ver arriba).
func ataqueJuzgar(t *testing.T, r ataqueResultado, procesador, reloj time.Duration, salidaMB int) {
	t.Helper()
	memMB := ataqueNum("ATAQUE_MEM_MB", 768)
	resumen := fmt.Sprintf("tardó %d ms (%d ms de procesador), salida %d KiB, pico %d MiB, rechazado por los topes: %v", r.ms, r.cpu, r.salida>>10, r.picoMB, r.costoso)
	if r.motivo != "" {
		t.Errorf("%s (%s)", r.motivo, resumen)
		return
	}
	if procesador > 0 && time.Duration(min(r.cpu, r.ms))*time.Millisecond > procesador {
		t.Errorf("gastó más procesador que %s: %s", procesador, resumen)
	}
	if reloj > 0 && time.Duration(r.ms)*time.Millisecond > reloj {
		t.Errorf("fuera de plazo (%s): %s", reloj, resumen)
	}
	if r.salida > salidaMB<<20 {
		t.Errorf("salida mayor que %d MiB: %s", salidaMB, resumen)
	}
	if r.picoMB > memMB {
		t.Errorf("memoria mayor que %d MiB: %s", memMB, resumen)
	}
	if !t.Failed() {
		t.Log(resumen)
	}
}

// TestAtaqueTextos pasa cada texto hostil por cada camino público, de uno en uno.
func TestAtaqueTextos(t *testing.T) {
	if os.Getenv("GOMAXPROCS") == "" {
		t.Setenv("GOMAXPROCS", "2") // lo heredan los hijos
	}
	var peorReloj, peorCPU int
	var dondeReloj, dondeCPU string
	for _, f := range ataqueFamilias {
		plazo := ataquePlazo() * time.Duration(f.plazo)
		var reloj time.Duration
		if ataqueMidiendo() {
			reloj = plazo
		}
		salidaMB := ataqueNum("ATAQUE_SALIDA_MB", 16) * f.plazo
		for _, e := range f.entradas {
			t.Run(e.nombre, func(t *testing.T) {
				for _, tam := range ataqueTamanos {
					if len(f.tamanos) > 0 && f.tamanos[0] != tam.nombre {
						continue
					}
					for _, c := range f.caminos {
						t.Run(tam.nombre+"/"+c.nombre, func(t *testing.T) {
							r := ataqueLanzar(t, 5*plazo, ataqueEnvEntrada+"="+e.nombre, ataqueEnvCamino+"="+c.nombre, ataqueEnvTam+"="+strconv.Itoa(tam.n))
							caso := e.nombre + "/" + tam.nombre + "/" + c.nombre
							if r.ms > peorReloj {
								peorReloj, dondeReloj = r.ms, caso
							}
							if r.cpu > peorCPU {
								peorCPU, dondeCPU = r.cpu, caso
							}
							ataqueJuzgar(t, r, plazo, reloj, salidaMB)
						})
					}
				}
			})
		}
	}
	t.Logf("peor caso: %d ms de reloj (%s), %d ms de procesador (%s)", peorReloj, dondeReloj, peorCPU, dondeCPU)
}

const (
	ataqueVezProteger = "1"
	ataqueVezMedir    = "medir"
)

// ataqueALaVez lanza el hijo que pinta a la vez esa entrada.
func ataqueALaVez(t *testing.T, nombre, vez string) ataqueResultado {
	t.Helper()
	return ataqueLanzar(t, 90*time.Second, ataqueEnvEntrada+"="+nombre, ataqueEnvVez+"="+vez, ataqueEnvTam+"="+strconv.Itoa(ataqueComentario))
}

func ataqueNombresALaVez() []string {
	nombres := []string{"mezcla"}
	for _, e := range ataqueEntradas {
		nombres = append(nombres, e.nombre)
	}
	return nombres
}

// TestAtaqueALaVez pinta varios hostiles a la vez y exige lo que protege, con la máquina cargada o sin cargar.
func TestAtaqueALaVez(t *testing.T) {
	for _, malo := range []string{"<script>", `<img src=x onerror=a()>`, "<a href=\" JavaScript:a()\">", `<a href="java&#10;script:a()">`} {
		if ataqueEjecutable(malo) == "" {
			t.Fatalf("la comprobación no ve %s", malo)
		}
	}
	for _, nombre := range append(ataqueNombresALaVez(), "inyeccion") {
		t.Run(nombre, func(t *testing.T) {
			ataqueJuzgar(t, ataqueALaVez(t, nombre, ataqueVezProteger), 0, 0, 16)
		})
	}
}

// TestAtaqueALaVezVelocidad exige que durante el ataque un documento normal siga saliendo en menos de dos segundos, y anota
// la peor espera. Es una medida: con otra carga no dice nada del código.
func TestAtaqueALaVezVelocidad(t *testing.T) {
	if !ataqueMidiendo() {
		t.Skip("es una medida: ATAQUE_MEDIR=1 en una máquina sin otra carga")
	}
	peor, donde := 0, ""
	for _, nombre := range ataqueNombresALaVez() {
		t.Run(nombre, func(t *testing.T) {
			r := ataqueALaVez(t, nombre, ataqueVezMedir)
			if r.ms > peor {
				peor, donde = r.ms, nombre
			}
			ataqueJuzgar(t, r, 0, 2*time.Second, 16) // aquí «tardó» es la peor espera del documento normal
		})
	}
	t.Logf("peor espera del documento normal durante el ataque: %d ms (%s), %d procesadores", peor, donde, runtime.GOMAXPROCS(0))
}

// primero y leidas son para las pruebas que no miran el error.
func primero[T any](v T, _ error) T { return v }

func leidas(s []byte) []md.Token { return primero(md.Tokens(context.Background(), s)) }
