// Package ui reúne los componentes templ del sistema de diseño de jighub. Las páginas se arman con Shell y estos componentes;
// los estilos y la isla del diff salen de web/src (se compilan a ../static/dist). Guía de uso: docs/diseno/SISTEMA-DE-DISENO.md.
package ui

import (
	"context"
	"hash/fnv"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/a-h/templ"

	"jighub/internal/fecha"
	"jighub/internal/idioma"
	"jighub/internal/textos"
)

// Rutas fijas que usa el shell. Cámbialas al arrancar si el servidor monta otras.
var (
	RutaInicio    = "/"
	RutaProyectos = "/proyectos"
	RutaEntrar    = "/entrar"
	RutaSalir     = "/salir" // el shell la pide con POST y el token _csrf
)

// Ahora es el reloj de los componentes; las pruebas y la galería pueden sustituirlo.
var Ahora = time.Now

// Crumb es un tramo de las migas. Sin Href es el tramo actual. Mono pinta el texto en la fuente de código (para @N y rutas).
type Crumb struct {
	Label string
	Href  string
	Mono  bool
}

// UserChip es el bloque de usuario. CSRF es el token que el formulario de salida manda como _csrf.
type UserChip struct {
	Name   string
	Handle string
	CSRF   string
}

// Banner es un aviso del shell con un enlace (por ejemplo, un acceso nuevo a la cuenta). Kind como en Flash.
type Banner struct {
	Kind string
	Text string
	Href string
	Link string
}

// ShellProps son los datos del documento completo.
type ShellProps struct {
	Title     string      // título de la pestaña; el shell añade «| jighub»
	Crumbs    []Crumb     // ruta de la cabecera
	Active    string      // Key del NavItem abierto
	Inbox     int         // cuántos avisos nuevos hay en «Avisos»
	Admin     bool        // administra la instalación: ve Moderación y Administración
	ModBadge  int         // reportes abiertos de la instalación
	Project   *ProjectNav // nil fuera de un proyecto
	Privado   bool        // el proyecto no es público: la pestaña se vigila y se vacía si se pierde el permiso
	User      *UserChip   // nil muestra «Entrar»
	Visitante bool        // inicio sin cuenta: la cabecera es solo marca, Documentación y Entrar
	// SesionSinLeer: no se sabe si hay sesión (User va nil): la cabecera no ofrece «Entrar».
	SesionSinLeer bool
	// Cerrado dice si quien mira no puede abrir href (sin cuenta, lo que manda a entrar): lo que no se puede abrir no se
	// ofrece. nil: se ofrece todo.
	Cerrado   func(href string) bool
	News      bool    // hay novedades de la versión sin leer: marca en el menú de la cuenta
	Island    string  // "diff" o "": precarga el JS y CSS de la isla de esta página
	Aviso     string  // aviso del mantenimiento, encima del contenido (vacío: ninguno)
	Banner    *Banner // aviso con enlace, encima del Flash (nil: ninguno)
	Frozen    *Banner // ventana de congelación que rige o empieza pronto (nil: ninguna)
	Flash     string  // aviso de la sesión (se muestra arriba del contenido)
	FlashKind string  // ok | aviso | peligro | info (por defecto info)
	FlashFijo bool    // Flash es un estado de la página, no el resultado de una acción
	FeedHref  string  // feed Atom de la página (<link rel="alternate">); vacío no pone ninguno
	FeedTitle string  // título del feed
	Tema      string  // "claro" | "oscuro" | "" (lo que diga la cookie jighub_tema); evita el parpadeo del primer pintado
	Meta      *Meta   // SEO y tarjeta social; nil = la página no se indexa (noindex y nada más)
}

// Meta son los metadatos de una página que puede ver cualquiera (internal/web/seo.go decide cuándo existe). Las URL van absolutas:
// salen de JIGHUB_BASE_URL. Sin Meta el shell solo pide que no se indexe: lo privado y lo que lleva sesión nunca filtra nada.
type Meta struct {
	Title       string // og:title y twitter:title
	Description string
	URL         string // canónica
	Type        string // og:type: website | article | profile
	Image       string // tarjeta social 1200 por 630
	ImageAlt    string
	NoIndex     bool // página pública pero no indexable (por ejemplo una búsqueda)
}

// ---------- auxiliares ----------

func itoa(n int) string { return strconv.Itoa(n) }

// cifra es cifraEs de web: punto de millar solo desde 10 000.
func cifra(n int) string {
	s := strconv.Itoa(n)
	if n < 10000 {
		return s
	}
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "." + s[i:]
	}
	return s
}

func tituloPagina(t string) string {
	if t == "" {
		return "jighub"
	}
	return t + " | jighub"
}

func htmlAttrs(tema string) templ.Attributes {
	if tema == "claro" || tema == "oscuro" {
		return templ.Attributes{"data-tema": tema}
	}
	return nil
}

// iniciales: dos letras de un nombre de agente («diff-mejoras» da DM, «carmen» da CA).
func iniciales(nombre string) string {
	partes := strings.FieldsFunc(nombre, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	var rs []rune
	switch {
	case len(partes) == 0:
		return "?"
	case len(partes) == 1:
		rs = []rune(partes[0])
		if len(rs) > 2 {
			rs = rs[:2]
		}
	default:
		rs = []rune{[]rune(partes[0])[0], []rune(partes[1])[0]}
	}
	return strings.ToUpper(string(rs))
}

// claseAvatar: color estable (8 tonos) por hash del nombre.
func claseAvatar(nombre string) string {
	h := fnv.New32a()
	_, _ = h.Write([]byte(strings.ToLower(nombre)))
	return "av-" + itoa(int(h.Sum32()%8))
}

// RelIn da la hora relativa en el idioma de quien mira («5 min ago», «ayer», «12 dic 2026»).
func RelIn(ctx context.Context, t time.Time) string {
	if t.IsZero() {
		return ""
	}
	d := Ahora().Sub(t)
	switch {
	case d < -time.Minute: // una fecha por venir (cuándo vence algo): el día, no «ahora»
		return idioma.Dia(ctx, t.Local())
	case d < 0:
		return textos.ComunAhora.T(ctx)
	case d < time.Minute:
		return textos.ComunHaceUnMomento.T(ctx)
	case d < time.Hour:
		return textos.ComunHaceMin.T(ctx, int(d.Minutes()))
	case d < 24*time.Hour:
		return textos.ComunHaceHoras.T(ctx, int(d.Hours()))
	case d < 48*time.Hour:
		return textos.ComunAyer.T(ctx)
	case d < 30*24*time.Hour:
		return textos.ComunHaceDias.T(ctx, int(d.Hours()/24))
	}
	return idioma.Dia(ctx, t.Local())
}

// Rel es RelIn en español, para lo que todavía no pasa el idioma.
func Rel(t time.Time) string { return RelIn(idioma.Con(context.Background(), string(idioma.ES)), t) }

// Fecha y FechaHora son las dos formas visibles de una fecha en la web: «21 dic 2026» y «21 dic 2026, 18:29».
// No cambian de zona: quien pinta un instante pasa t.Local(); un día sin hora se pasa tal cual.
func Fecha(t time.Time) string     { return fecha.Dia(t) }
func FechaHora(t time.Time) string { return fecha.DiaHora(t) }

func fechaISO(t time.Time) string { return t.UTC().Format(time.RFC3339) }

func actual(activo bool) templ.Attributes {
	if activo {
		return templ.Attributes{"aria-current": "page"}
	}
	return nil
}

func flashKind(k string) string {
	switch k {
	case "ok", "aviso", "peligro", "info":
		return k
	}
	return "info"
}

func flashIcon(k string) string {
	switch flashKind(k) {
	case "ok":
		return "circle-check"
	case "aviso", "peligro":
		return "triangle-alert"
	}
	return "info"
}
