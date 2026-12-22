package highlight

import (
	"encoding/json"
	"html"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/lexers"
)

// El resaltado solo puede pintar: ninguna regla del CSS del sitio que alcance una clase suya puede esconder, mover ni cambiar el
// texto. Con `class="sr"` (la de «solo lector de pantalla») las expresiones regulares no se veían.

var soloPintan = map[string]bool{"color": true, "font-style": true, "font-weight": true}

var (
	reComentarioCSS = regexp.MustCompile(`(?s)/\*.*?\*/`)
	reReglaCSS      = regexp.MustCompile(`([^{}]+)\{([^{}]*)\}`)
	reClaseCSS      = regexp.MustCompile(`\.(-?[A-Za-z_][A-Za-z0-9_-]*)`)
)

func TestLasClasesDelResaltadoSoloPintan(t *testing.T) {
	emitidas := map[string]bool{}
	for tipo := range chroma.StandardTypes {
		c := class(tipo)
		if c == "" {
			continue
		}
		if !strings.HasPrefix(c, ClassPrefix) {
			t.Errorf("%s sale con la clase %q, sin el prefijo %q", tipo, c, ClassPrefix)
		}
		emitidas[c] = true
	}
	if !emitidas[ClassPrefix+"sr"] || len(emitidas) < 60 {
		t.Fatalf("faltan clases: %d", len(emitidas))
	}

	hojas, err := filepath.Glob(filepath.Join("..", "..", "web", "src", "css", "*.css"))
	if err != nil || len(hojas) < 10 {
		t.Fatalf("no encuentro el CSS: %d hojas, %v", len(hojas), err)
	}
	pintadas := map[string]bool{}
	for _, hoja := range hojas {
		b, err := os.ReadFile(hoja)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range reReglaCSS.FindAllStringSubmatch(reComentarioCSS.ReplaceAllString(string(b), ""), -1) {
			selector, cuerpo := strings.TrimSpace(r[1]), r[2]
			for _, m := range reClaseCSS.FindAllStringSubmatch(selector, -1) {
				clase := m[1]
				if !emitidas[clase] {
					if strings.HasPrefix(clase, ClassPrefix) {
						t.Errorf("%s: %q no es una clase del resaltado", filepath.Base(hoja), clase)
					}
					continue
				}
				pintadas[clase] = true
				for _, d := range strings.Split(cuerpo, ";") {
					prop, valor, _ := strings.Cut(d, ":")
					prop = strings.TrimSpace(prop)
					if prop == "" {
						continue
					}
					if !soloPintan[prop] || strings.Contains(valor, "transparent") {
						t.Errorf("%s: la regla %q alcanza la clase de resaltado %q y pone %q", filepath.Base(hoja), selector, clase, strings.TrimSpace(d))
					}
				}
			}
		}
	}
	for _, c := range []string{"k", "s", "c1", "sr", "nf", "nv"} {
		if !pintadas[ClassPrefix+c] {
			t.Errorf("ninguna regla del CSS colorea %q", ClassPrefix+c)
		}
	}
}

func TestLaExpresionRegularSeVe(t *testing.T) {
	const src = "export DEBUG= /;echo oculto;#/\n"
	r := linesLangHere(t.Context(), "js", []byte(src))
	if len(r.Lines) != 1 || !strings.Contains(r.Lines[0], `<span class="hl-sr">/;echo oculto;#/</span>`) {
		t.Fatalf("la expresión regular: %q", r.Lines)
	}
}

type muestra struct {
	Lenguaje string `json:"lenguaje"`
	Alias    string `json:"alias,omitempty"`   // para un bloque de markdown
	Archivo  string `json:"archivo,omitempty"` // para la vista de código
	Texto    string `json:"texto"`
}

// generica lleva de todo un poco, para los lexers de chroma que no traen ejemplo.
const generica = `#!/bin/sh
// comentario /* otro */ -- y # más
export DEBUG= /;echo oculto;#/
const x = /ab+c/gi; s = "cadena \n ${v}" + 'c' + 42 + 0x1F + 3.5
<a href="#x" class='y'>texto &amp; más</a>
if (a >= b) { return fn(@dec, :sym, $var, %fmt) }
[seccion]
clave = valor
- lista: true
`

const maxMuestra = 3 << 10

var (
	reAliasMarkdown = regexp.MustCompile(`^[a-z0-9_+#.-]{1,30}$`)
	reNombreSimple  = regexp.MustCompile(`^[A-Za-z0-9_.*+-]+$`)
)

// muestras devuelve un texto por cada lenguaje admitido: el ejemplo que trae chroma, o generica.
func muestras(t *testing.T) []muestra {
	out, err := exec.Command("go", "list", "-m", "-f", "{{.Dir}}", "github.com/alecthomas/chroma/v2").Output()
	if err != nil {
		t.Fatalf("no sé dónde está chroma: %v", err)
	}
	ejemplos := map[chroma.Lexer]string{}
	raiz := filepath.Join(strings.TrimSpace(string(out)), "lexers", "testdata")
	err = filepath.WalkDir(raiz, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".actual") {
			return err
		}
		nombre := strings.TrimSuffix(d.Name(), ".actual")
		if dir := filepath.Dir(p); dir != raiz {
			nombre = filepath.Base(dir)
		}
		if l := lexers.Get(nombre); l != nil && ejemplos[l] == "" {
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			ejemplos[l] = string(b)
		}
		return nil
	})
	if err != nil || len(ejemplos) < 100 {
		t.Fatalf("pocos ejemplos de chroma: %d, %v", len(ejemplos), err)
	}
	var ms []muestra
	for _, l := range append(append([]chroma.Lexer{}, lexers.GlobalLexerRegistry.Lexers...), lexerGoMod, lexerDotenv, lexerIgnore) {
		cfg := l.Config()
		texto := ejemplos[l]
		if texto == "" {
			texto = generica
		}
		if len(texto) > maxMuestra {
			texto = texto[:strings.LastIndexByte(texto[:maxMuestra], '\n')+1]
		}
		texto = strings.ToValidUTF8(Normalize([]byte(texto)), "?") + "\n"
		m := muestra{Lenguaje: cfg.Name, Texto: texto}
		for _, a := range append([]string{strings.ToLower(cfg.Name)}, cfg.Aliases...) {
			if a != "math" && a != "mermaid" && a != "suggestion" && reAliasMarkdown.MatchString(a) && lexers.Get(a) == l {
				m.Alias = a
				break
			}
		}
		for _, g := range cfg.Filenames {
			if reNombreSimple.MatchString(g) {
				m.Archivo = strings.ReplaceAll(g, "*", "x")
				break
			}
		}
		// Los lexers propios no declaran nombres: se eligen en lexerPorNombre.
		switch l {
		case lexerGoMod:
			m.Archivo = "go.mod"
		case lexerDotenv:
			m.Archivo = "x.env"
		case lexerIgnore:
			m.Archivo = ".xignore"
		}
		ms = append(ms, m)
	}
	return ms
}

var reEtiqueta = regexp.MustCompile(`<[^>]*>`)

// TestTodosLosLenguajesConservanElTexto recorre los lenguajes admitidos: lo que sale, quitadas las marcas, es el archivo, y toda
// marca es un span con una clase del resaltado. Con JIGHUB_MUESTRAS=<archivo> deja las muestras para el recorrido en navegador.
func TestTodosLosLenguajesConservanElTexto(t *testing.T) {
	ms := muestras(t)
	marca := regexp.MustCompile(`^(<span class="` + ClassPrefix + `[a-z0-9]+">|</span>)$`)
	propios := []chroma.Lexer{lexerGoMod, lexerDotenv, lexerIgnore}
	for _, m := range ms {
		l := lexers.Get(m.Lenguaje)
		for _, propio := range propios {
			if propio.Config().Name == m.Lenguaje {
				l = propio
			}
		}
		text := Normalize([]byte(m.Texto))
		r := colour(l, text, strings.Split(text, "\n"), time.Now().Add(20*time.Second))
		if r.Lines == nil {
			t.Logf("%s: el lexer no puede con su muestra y sale sin colorear", m.Lenguaje)
			continue
		}
		junto := strings.Join(r.Lines, "\n")
		for _, tag := range reEtiqueta.FindAllString(junto, -1) {
			if !marca.MatchString(tag) {
				t.Errorf("%s: marca inesperada %q", m.Lenguaje, tag)
				break
			}
		}
		if got := html.UnescapeString(reEtiqueta.ReplaceAllString(junto, "")); got != text {
			i := 0
			for i < len(got) && i < len(text) && got[i] == text[i] {
				i++
			}
			t.Errorf("%s: el texto cambia en el byte %d: sale %q, el archivo dice %q", m.Lenguaje, i, got[i:min(i+40, len(got))], text[i:min(i+40, len(text))])
		}
	}
	if destino := os.Getenv("JIGHUB_MUESTRAS"); destino != "" {
		var clases []string
		for tipo := range chroma.StandardTypes {
			if c := class(tipo); c != "" {
				clases = append(clases, c)
			}
		}
		slices.Sort(clases)
		b, err := json.Marshal(map[string]any{"clases": slices.Compact(clases), "muestras": ms})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(destino, b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}
