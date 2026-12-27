package terminal

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"jighub/internal/terminalid"
)

// Cada orden escrita en la documentación, en la ayuda del programa y en los mensajes del código existe en la tabla, con
// esas opciones, esos valores y no más argumentos de los que admite. Las que van enteras en un bloque de código, además,
// con los obligatorios. No hace falta servidor: con -v dice cuántas miró de cada sitio.

// ordenEscrita es una orden leída de un texto, sin el nombre del programa.
type ordenEscrita struct {
	donde, texto string
	// entera es la de una línea de un bloque de código: se copia y se ejecuta.
	entera bool
}

var (
	reHueco       = regexp.MustCompile(`<[^<>]*>|%[-+#0-9.]*[a-z]`)
	rePegado      = regexp.MustCompile(`([a-z])%[sd]`)
	reOpcional    = regexp.MustCompile(`\[[^\[\]]*\]`)
	rePalabraDe   = regexp.MustCompile(`'[^']*'|"[^"]*"|[^\s"']+`)
	reRuta        = regexp.MustCompile(`^[a-záéíóúñ][a-záéíóúñ0-9-]*$`)
	reValoresDe   = regexp.MustCompile(`--([a-z-]+) ([a-z_]+(?:\|[a-z_]+)+)(?:[\] )]|$)`)
	reInicioLinea = regexp.MustCompile(`(?:^\s*(?:\$ )?(?:[A-Z_]+=\S+ )*|\|\s*|&&\s*|;\s*|\$\()` + terminalid.Nombre + ` `)
	reCitada      = regexp.MustCompile("`" + terminalid.Nombre + " ([^`]*)`|«" + terminalid.Nombre + " ([^»]*)»|“" + terminalid.Nombre + " ([^”]*)”")
	reCerca       = regexp.MustCompile("^\\s*(`{3,}|~{3,})\\s*([a-z]*)")
)

var (
	reSubordenes   = regexp.MustCompile(`\[([a-z][^\[\]]*\|[^\[\]]*)\]`)
	reAlternativas = regexp.MustCompile(`(^|\s)([a-z-]+(?:\|[a-z-]+)+)($|\s)`)
)

// variantes deshace la notación de «una de varias» (`ver|crear`, `[activar --aviso T | quitar]`): se miran todas.
func variantes(texto string) []string {
	texto = strings.ReplaceAll(texto, `\|`, "|")
	if m := reSubordenes.FindStringSubmatchIndex(texto); m != nil {
		out := variantes(texto[:m[0]] + texto[m[1]:])
		for _, x := range strings.Split(texto[m[2]:m[3]], "|") {
			out = append(out, variantes(texto[:m[0]]+strings.TrimSpace(x)+texto[m[1]:])...)
		}
		return out
	}
	// Solo antes de la primera opción: los valores de una opción también se escriben a|b.
	antes, _, _ := strings.Cut(texto, "--")
	if m := reAlternativas.FindStringSubmatchIndex(antes); m != nil {
		var out []string
		for _, x := range strings.Split(texto[m[4]:m[5]], "|") {
			out = append(out, variantes(texto[:m[4]]+x+texto[m[5]:])...)
		}
		return out
	}
	return []string{texto}
}

// cortarOrden deja lo que es de la orden: hasta la tubería, la redirección, el comentario o el cierre de la frase.
func cortarOrden(s string) []string {
	// Un formato pegado a una palabra («visto%s») añade opciones que solo se saben al correr.
	s = reHueco.ReplaceAllString(rePegado.ReplaceAllString(s, "$1"), "X")
	var out []string
	for _, x := range rePalabraDe.FindAllString(s, -1) {
		if x == "<" || x == ">" || x == "|" || x == "&&" || x == "#" || x == "2>&1" || strings.HasPrefix(x, ">") {
			break
		}
		fin := false
		if !strings.HasPrefix(x, `"`) && !strings.HasPrefix(x, "'") {
			if i := strings.IndexAny(x, ";)»”`"); i >= 0 {
				x, fin = x[:i], true
			}
		}
		if x = strings.Trim(x, `"'`); x != "" {
			out = append(out, x)
		}
		if fin {
			break
		}
	}
	return out
}

// revisarEscrita dice qué tiene una orden escrita que la tabla no admita; «» si está bien o si no es una orden.
func revisarEscrita(todas []orden, e ordenEscrita) string {
	vs := variantes(e.texto)
	for _, v := range vs {
		if mal := revisarVariante(todas, ordenEscrita{e.donde, v, e.entera && len(vs) == 1}); mal != "" {
			return mal
		}
	}
	return ""
}

func revisarVariante(todas []orden, e ordenEscrita) string {
	texto := e.texto
	// Lo que va entre corchetes es notación de uso: se miran sus opciones, no los argumentos.
	uso := false
	for reOpcional.MatchString(texto) {
		uso = true
		texto = reOpcional.ReplaceAllStringFunc(texto, func(m string) string {
			var op []string
			for _, x := range strings.Fields(strings.Trim(m, "[]")) {
				if strings.HasPrefix(x, "--") {
					op = append(op, x)
				}
			}
			return strings.Join(op, " ")
		})
	}
	palabras := cortarOrden(texto)
	if len(palabras) == 0 || slices.Contains([]string{"ayuda", "X", "…"}, palabras[0]) || strings.HasPrefix(palabras[0], "-") {
		return ""
	}
	if slices.ContainsFunc(palabras, func(p string) bool { return strings.Contains(p, "…") || strings.Contains(p, "...") }) {
		uso = true
	}
	// La ruta más larga que encaja, como `correr`.
	var o *orden
	largo := 0
	for i := range todas {
		if r := strings.Fields(todas[i].ruta); len(r) > largo && len(palabras) >= len(r) && slices.Equal(palabras[:len(r)], r) {
			o, largo = &todas[i], len(r)
		}
	}
	opciones := func(os []orden) []string {
		out := []string{"json", "campos", "servidor", "ayuda", "help"}
		for _, x := range os {
			out = append(append(out, x.marcas...), x.valores...)
		}
		return out
	}
	if o == nil {
		// El principio de varias («jh pagina»): las opciones son de alguna de ellas.
		var n int
		for n < len(palabras) && reRuta.MatchString(palabras[n]) {
			n++
		}
		var suyas []orden
		for _, x := range todas {
			if r := strings.Fields(x.ruta); len(r) >= n && slices.Equal(r[:n], palabras[:n]) {
				suyas = append(suyas, x)
			}
		}
		if n == 0 || len(suyas) == 0 {
			return "no es una orden"
		}
		for _, p := range palabras[n:] {
			if nombre, es := strings.CutPrefix(p, "--"); es && !slices.Contains(opciones(suyas), strings.SplitN(nombre, "=", 2)[0]) {
				return "ninguna de esas órdenes tiene " + p
			}
		}
		return ""
	}
	valores := map[string][]string{}
	for _, m := range reValoresDe.FindAllStringSubmatch(o.opts, -1) {
		valores[m[1]] = strings.Split(m[2], "|")
	}
	sueltos := 0
	for resto := palabras[largo:]; len(resto) > 0; resto = resto[1:] {
		if resto[0] == "--" {
			sueltos += len(resto) - 1
			break
		}
		nombre, opcion := strings.CutPrefix(resto[0], "--")
		if resto[0] == "-o" && slices.Contains(o.valores, "o") {
			nombre, opcion = "o", true
		}
		if !opcion {
			sueltos++
			continue
		}
		nombre, valor, pegado := strings.Cut(nombre, "=")
		nombre = strings.TrimSuffix(nombre, "X") // un hueco pegado a la opción
		conValor := nombre == "servidor" || nombre == "campos" || slices.Contains(o.valores, nombre)
		switch {
		case nombre == "ayuda" || nombre == "help" || slices.Contains(o.marcas, nombre) || nombre == "json" && !o.sinJSON:
		case conValor:
			if !pegado {
				if len(resto) > 1 && !strings.HasPrefix(resto[1], "--") {
					valor, resto = resto[1], resto[1:]
				} else if e.entera && !uso {
					return "a --" + nombre + " le falta el valor"
				}
			}
			if admite := valores[nombre]; admite != nil && reRuta.MatchString(valor) {
				for _, v := range strings.Split(valor, ",") {
					if !slices.Contains(admite, v) {
						return "--" + nombre + " no admite «" + v + "»: " + strings.Join(admite, "|")
					}
				}
			}
		default:
			return "«" + o.ruta + "» no tiene --" + nombre
		}
	}
	if uso {
		return ""
	}
	if sueltos > o.n+o.mas {
		return "sobran argumentos: " + usoDe(*o)
	}
	minimo := o.n
	// Sin el proyecto, en una carpeta de jig: entonces ninguno de los que hay es un proyecto.
	if deduceDeCarpeta(*o) && !slices.ContainsFunc(palabras[largo:], reProyecto.MatchString) {
		minimo--
	}
	if e.entera && sueltos < minimo && !slices.ContainsFunc(palabras, func(p string) bool { return p == "--ayuda" || p == "--help" }) {
		return "faltan argumentos: " + usoDe(*o)
	}
	return ""
}

// ordenesDeUnMarkdown lee las órdenes de los bloques de código (enteras) y las citadas en la prosa.
func ordenesDeUnMarkdown(donde, texto string) (out []ordenEscrita) {
	texto = strings.NewReplacer("{{terminal}}", terminalid.Nombre, "{{terminal_var}}", variableConfig).Replace(texto)
	cerca, sigue, propia := "", "", false
	for i, l := range strings.Split(texto, "\n") {
		aqui := donde + ":" + strconv.Itoa(i+1)
		if m := reCerca.FindStringSubmatch(l); m != nil {
			switch {
			case cerca == "":
				cerca = m[1]
			case strings.HasPrefix(m[1], cerca):
				cerca, propia = "", false
			}
			continue
		}
		// Un bloque que define su propia función con ese nombre no llama al programa.
		if strings.HasPrefix(l, terminalid.Nombre+"() ") {
			propia = true
		}
		if propia && cerca != "" {
			continue
		}
		if cerca == "" {
			for _, m := range reCitada.FindAllStringSubmatch(l, -1) {
				out = append(out, ordenEscrita{aqui, m[1] + m[2] + m[3], false})
			}
			continue
		}
		if sigue != "" {
			l, sigue = sigue+" "+strings.TrimSpace(l), ""
		}
		if antes, es := strings.CutSuffix(strings.TrimRight(l, " "), `\`); es {
			sigue = strings.TrimRight(antes, " ")
			continue
		}
		for _, at := range reInicioLinea.FindAllStringIndex(l, -1) {
			out = append(out, ordenEscrita{aqui, l[at[1]:], true})
		}
	}
	return out
}

// ordenesDeUnTexto lee las de la ayuda de una orden o las de una frase del código: las citadas y las líneas que empiezan
// por el programa (los ejemplos).
func ordenesDeUnTexto(donde, texto string) (out []ordenEscrita) {
	for _, m := range reCitada.FindAllStringSubmatch(texto, -1) {
		out = append(out, ordenEscrita{donde, m[1] + m[2] + m[3], false})
	}
	for _, l := range strings.Split(texto, "\n") {
		if resto, es := strings.CutPrefix(strings.TrimLeft(l, " "), terminalid.Nombre+" "); es && strings.HasPrefix(l, "  ") {
			out = append(out, ordenEscrita{donde, resto, true})
		}
	}
	return out
}

// cadenaDe junta una expresión de cadenas; lo que no se sabe hasta correr queda como un hueco.
func cadenaDe(x ast.Expr) (string, bool) {
	switch v := x.(type) {
	case *ast.BasicLit:
		if v.Kind == token.STRING {
			s, err := strconv.Unquote(v.Value)
			return s, err == nil
		}
	case *ast.BinaryExpr:
		a, hayA := cadenaDe(v.X)
		b, hayB := cadenaDe(v.Y)
		if v.Op == token.ADD && (hayA || hayB) {
			if !hayA {
				a = "<x>"
			}
			if !hayB {
				b = "<x>"
			}
			return a + b, true
		}
	case *ast.SelectorExpr:
		if p, es := v.X.(*ast.Ident); es && p.Name == "terminalid" && v.Sel.Name == "Nombre" {
			return terminalid.Nombre, true
		}
	case *ast.ParenExpr:
		return cadenaDe(v.X)
	}
	return "", false
}

func ordenesDelCodigo(t *testing.T, raiz string) (out []ordenEscrita) {
	err := filepath.WalkDir(raiz, func(ruta string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(ruta, ".go") || strings.HasSuffix(ruta, "_test.go") || strings.HasSuffix(ruta, "_templ.go") {
			return err
		}
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, ruta, nil, 0)
		if err != nil {
			return err
		}
		ast.Inspect(f, func(n ast.Node) bool {
			x, es := n.(ast.Expr)
			if !es {
				return true
			}
			s, hay := cadenaDe(x)
			if !hay {
				return true
			}
			p := fset.Position(x.Pos())
			// En muchos mensajes el nombre del programa llega como argumento del formato.
			s = strings.NewReplacer("«%s ", "«"+terminalid.Nombre+" ", "“%s ", "“"+terminalid.Nombre+" ", "`%s ", "`"+terminalid.Nombre+" ").Replace(s)
			out = append(out, ordenesDeUnTexto(strings.TrimPrefix(p.Filename, "../../")+":"+strconv.Itoa(p.Line), s)...)
			return false
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestLasOrdenesEscritasSePuedenEjecutar(t *testing.T) {
	todas := ordenes()
	revisar := func(sitio string, minimo int, escritas []ordenEscrita) {
		t.Run(sitio, func(t *testing.T) {
			enteras := 0
			for _, e := range escritas {
				if e.entera {
					enteras++
				}
				if mal := revisarEscrita(todas, e); mal != "" {
					t.Errorf("%s: «%s %s»: %s", e.donde, terminalid.Nombre, e.texto, mal)
				}
			}
			t.Logf("%d órdenes, %d de ellas enteras", len(escritas), enteras)
			if len(escritas) < minimo {
				t.Errorf("se esperaban al menos %d: revisa las expresiones", minimo)
			}
		})
	}
	deMarkdown := func(patrones ...string) (out []ordenEscrita) {
		for _, patron := range patrones {
			files, err := filepath.Glob(patron)
			if err != nil || len(files) == 0 {
				t.Fatal(patron, err)
			}
			for _, file := range files {
				raw, err := os.ReadFile(file)
				if err != nil {
					t.Fatal(err)
				}
				out = append(out, ordenesDeUnMarkdown(strings.TrimPrefix(file, "../"), string(raw))...)
			}
		}
		return out
	}
	revisar("ayuda en español", 500, deMarkdown("../web/ayuda/*.md"))
	revisar("ayuda en inglés", 500, deMarkdown("../web/ayuda/en/*.md"))
	revisar("docs", 100, deMarkdown("../../docs/*.md", "../../docs/design/*.md", "../../AGENTS.md", "../../README.md"))
	var deLaTabla []ordenEscrita
	for _, o := range todas {
		deLaTabla = append(deLaTabla, ordenesDeUnTexto("ayuda de «"+o.ruta+"»", o.ayuda)...)
		deLaTabla = append(deLaTabla, ordenesDeUnTexto("ayuda en inglés de «"+o.ruta+"»", ayudaIngles[o.ruta])...)
	}
	revisar("ayuda de cada orden", 50, deLaTabla)
	revisar("mensajes del código", 100, ordenesDelCodigo(t, ".."))
}

func TestElRevisorDeOrdenesEscritasSabeFallar(t *testing.T) {
	todas := ordenes()
	for _, mala := range []ordenEscrita{
		{texto: "propuesta aprobar o/p 4"},
		{texto: "issue ver o/p 1 --linea 2"},
		{texto: "issue ver o/p 1 2 3"},
		{texto: "pendientes --ver ajenas"},
		{texto: "propuesta ver o/p", entera: true},
		{texto: "issue ver o/p", entera: true},
		{texto: "simbolos|nada --tronco v1"},
		{texto: "issue comentar o/p 12 --texto", entera: true},
		{texto: "nada de esto"},
	} {
		if revisarEscrita(todas, mala) == "" {
			t.Errorf("%q pasó", mala.texto)
		}
	}
	for _, buena := range []string{"issue ver <org/proyecto> <n> [--json]", "pendientes --ver revisar", "issue comentar o/p 12 --texto \"a; b (c)\"", "issue ver 31",
		"instalacion mantenimiento [activar --aviso T \\| quitar]", "bajar <x> --git<x>"} {
		if mal := revisarEscrita(todas, ordenEscrita{texto: buena, entera: true}); mal != "" {
			t.Errorf("%q: %s", buena, mal)
		}
	}
	if got := ordenesDeUnMarkdown("x", "Usa `jh quien`.\n```sh\nexport A=1\ncat f | jh issue comentar o/p 1 --texto-de -\n```\n"); len(got) != 2 || got[0].entera || !got[1].entera {
		t.Errorf("markdown: %+v", got)
	}
}
