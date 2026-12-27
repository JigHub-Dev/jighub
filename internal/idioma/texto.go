package idioma

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Texto es un texto sin datos en los dos idiomas.
type Texto struct{ en, es string }

// Nuevo declara un texto: primero en inglés y después en español.
func Nuevo(en, es string) Texto {
	anotar(0, en, es)
	return Texto{en, es}
}

// T es el texto en el idioma de ctx.
func (t Texto) T(ctx context.Context) string { return elegir(ctx, t.en, t.es) }

// En es el texto en un idioma concreto.
func (t Texto) En(l Lengua) string {
	if l == ES {
		return t.es
	}
	return t.en
}

// Dice indica si s es este texto en cualquiera de los dos idiomas, sin mirar mayúsculas.
func (t Texto) Dice(s string) bool { return strings.EqualFold(s, t.en) || strings.EqualFold(s, t.es) }

// Con1 es un texto con un dato, escrito como en fmt: «Page %d». Si el orden cambia de un idioma a otro, con índice: «%[2]s».
type Con1[A any] struct{ en, es string }

// Nuevo1 declara un texto con un dato.
func Nuevo1[A any](en, es string) Con1[A] {
	anotar(1, en, es)
	return Con1[A]{en, es}
}

// En es el formato en un idioma, sin rellenar: para reconocer lo que se guardó ya escrito.
func (t Con1[A]) En(l Lengua) string {
	if l == ES {
		return t.es
	}
	return t.en
}

// T es el texto en el idioma de ctx con su dato puesto.
func (t Con1[A]) T(ctx context.Context, a A) string { return fmt.Sprintf(elegir(ctx, t.en, t.es), a) }

// Con2 es un texto con dos datos.
type Con2[A, B any] struct{ en, es string }

// Nuevo2 declara un texto con dos datos.
func Nuevo2[A, B any](en, es string) Con2[A, B] {
	anotar(2, en, es)
	return Con2[A, B]{en, es}
}

// En es el formato en un idioma, sin rellenar: para reconocer lo que se guardó ya escrito.
func (t Con2[A, B]) En(l Lengua) string {
	if l == ES {
		return t.es
	}
	return t.en
}

// T es el texto en el idioma de ctx con sus datos puestos.
func (t Con2[A, B]) T(ctx context.Context, a A, b B) string {
	return fmt.Sprintf(elegir(ctx, t.en, t.es), a, b)
}

// Con3 es un texto con tres datos.
type Con3[A, B, C any] struct{ en, es string }

// Nuevo3 declara un texto con tres datos.
func Nuevo3[A, B, C any](en, es string) Con3[A, B, C] {
	anotar(3, en, es)
	return Con3[A, B, C]{en, es}
}

// En es el formato en un idioma, sin rellenar: para reconocer lo que se guardó ya escrito.
func (t Con3[A, B, C]) En(l Lengua) string {
	if l == ES {
		return t.es
	}
	return t.en
}

// T es el texto en el idioma de ctx con sus datos puestos.
func (t Con3[A, B, C]) T(ctx context.Context, a A, b B, c C) string {
	return fmt.Sprintf(elegir(ctx, t.en, t.es), a, b, c)
}

// Plural es un texto que cambia con una cifra. Donde va la cifra se escribe «%s»: sale ya con el formato del idioma.
type Plural struct{ uno, varios, unoES, variosES string }

// NuevoPlural declara las cuatro formas: una y varias en inglés, y una y varias en español. La forma de uno puede no llevar la
// cifra («A file», «Un archivo»).
func NuevoPlural(uno, varios, unoES, variosES string) Plural {
	anotar(enPlural, uno, unoES)
	anotar(enPlural, varios, variosES)
	return Plural{uno, varios, unoES, variosES}
}

// T es la forma que toca a n, en el idioma de ctx.
func (p Plural) T(ctx context.Context, n int) string {
	forma := elegir(ctx, p.varios, p.variosES)
	if n == 1 {
		forma = elegir(ctx, p.uno, p.unoES)
	}
	return strings.Replace(forma, "%s", Numero(ctx, n), 1)
}

func elegir(ctx context.Context, en, es string) string {
	if Actual(ctx) == ES {
		return es
	}
	return en
}

// Plantilla declara un texto que se guarda ya relleno y se traduce al pintarlo: sus «%s» y «%d» los pone quien reconoce lo
// guardado, no T, que lo da tal cual. Los dos idiomas piden lo mismo y en el mismo orden.
func Plantilla(en, es string) Texto {
	anotar(enPlantilla, en, es)
	return Texto{en, es}
}

// enPlural y enPlantilla marcan en el registro lo que no es un texto con sus datos declarados.
const (
	enPlural    = -1
	enPlantilla = -2
)

type declarado struct {
	datos  int
	en, es string
}

// declarados se llena al arrancar, con los textos del programa, y no vuelve a crecer.
var declarados []declarado

func anotar(datos int, en, es string) { declarados = append(declarados, declarado{datos, en, es}) }

var marca = regexp.MustCompile(`%(\[(\d+)\])?[-+# 0]*\d*(\.\d+)?([a-zA-Z%])`)

// marcas da, por cada dato que el texto pone, su posición y su verbo («1d», «2s»), en orden de posición.
func marcas(s string) []string {
	var out []string
	sig := 1
	for _, m := range marca.FindAllStringSubmatch(s, -1) {
		if m[4] == "%" {
			continue
		}
		n := sig
		if m[2] != "" {
			n, _ = strconv.Atoi(m[2])
		}
		sig = n + 1
		out = append(out, strconv.Itoa(n)+m[4])
	}
	slices.Sort(out)
	return out
}

// Pares da el inglés y el español de todo lo declarado, para reconocer un texto que ya salió escrito en español.
func Pares() [][2]string {
	out := make([][2]string, len(declarados))
	for i, d := range declarados {
		out[i] = [2]string{d.en, d.es}
	}
	return out
}

// Fallos revisa todo lo declarado: que ningún idioma esté vacío y que los dos pongan los mismos datos, tantos como se
// declararon. Lo llama la prueba de internal/textos.
func Fallos() []string {
	var out []string
	for _, d := range declarados {
		if f := revisar(d); f != "" {
			out = append(out, fmt.Sprintf("%q / %q: %s", d.en, d.es, f))
		}
	}
	return out
}

func revisar(d declarado) string {
	if strings.TrimSpace(d.en) == "" || strings.TrimSpace(d.es) == "" {
		return "le falta un idioma"
	}
	switch d.datos {
	case 0:
		// Sin datos no se pasa por fmt: un «%s» saldría tal cual.
		for _, s := range []string{d.en, d.es} {
			if strings.Contains(s, "%s") || strings.Contains(s, "%d") || strings.Contains(s, "%[") {
				return "pide un dato y está declarado sin ninguno"
			}
		}
	case enPlural:
		for _, s := range []string{d.en, d.es} {
			if m := marcas(s); len(m) > 1 || (len(m) == 1 && m[0] != "1s") {
				return "una forma de plural solo admite un «%s», para la cifra"
			}
		}
	case enPlantilla:
		if !slices.Equal(marcas(d.en), marcas(d.es)) {
			return "los dos idiomas no ponen los mismos datos"
		}
	default:
		en, es := marcas(d.en), marcas(d.es)
		if !slices.Equal(en, es) {
			return "los dos idiomas no ponen los mismos datos"
		}
		if len(en) != d.datos {
			return fmt.Sprintf("se declaró con %d datos y pone %d", d.datos, len(en))
		}
	}
	return ""
}
