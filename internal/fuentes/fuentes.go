// Package fuentes reúne lo que explica por qué un archivo, unas líneas o una función son como son: cambios, conversaciones,
// documentos y lo que se intentó antes. jighub no contesta la pregunta: la contesta el agente de la persona con estas fuentes.
package fuentes

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/tapado"
)

const (
	// Max son las fuentes que salen como mucho.
	Max      = 40
	maxTitle = 200
	maxText  = 600
	wall     = 5 * time.Second // para todas las fuentes juntas
)

// Clase es qué es una fuente.
type Clase string

const (
	Cambio    Clase = "change"
	Nota      Clase = "note"
	Issue     Clase = "issue"
	Propuesta Clase = "proposal"
	Discusion Clase = "discussion"
	Hilo      Clase = "thread"
	Doc       Clase = "doc"
	Wiki      Clase = "wiki"
	Intentado Clase = "attempt"
)

// Relacion dice por qué sale una fuente. El orden de las constantes es el orden de la respuesta.
type Relacion int

const (
	EscribioLineas Relacion = iota
	CitaLineas
	EnlazadoDeSuCambio
	TocoArchivo
	MencionaNombre
)

var relationNames = [...]string{"wrote_lines", "cites_lines", "linked", "touched_file", "mentions"}

func (r Relacion) String() string {
	if r < 0 || int(r) >= len(relationNames) {
		return ""
	}
	return relationNames[r]
}

// MarshalText escribe la relación con su nombre.
func (r Relacion) MarshalText() ([]byte, error) { return []byte(r.String()), nil }

// Fuente es una cosa que leer, con su enlace.
type Fuente struct {
	Clase    Clase     `json:"kind"`
	Relacion Relacion  `json:"relation"`
	Ref      string    `json:"ref"` // «@5434», «#12», una ruta
	Titulo   string    `json:"title"`
	Texto    string    `json:"text,omitempty"`
	Autor    string    `json:"author,omitempty"`
	Fecha    time.Time `json:"date,omitzero"`
	From     int       `json:"from_line,omitempty"` // líneas del archivo que explica
	To       int       `json:"to_line,omitempty"`
	URL      string    `json:"url"` // del sitio, sin el host
	// Deshace es el «@N» que deshizo este cambio, si es una reversión: la vista no cuenta dos veces lo mismo.
	Deshace string `json:"-"`
	// Tramo dice que este cambio pasó por las líneas preguntadas, aunque ya no quede nada suyo en ellas.
	Tramo bool `json:"-"`
}

// Objetivo es por lo que se pregunta, ya resuelto: la función convertida en sus líneas y el @N que se mira.
type Objetivo struct {
	Path     string
	From, To int // 0, 0 es el archivo entero
	Symbol   string
	Trunk    string // "" es principal
	Tx       uint64
}

// Consulta es lo que recibe cada fuente. Quien la arma ya comprobó que Viewer puede leer el código del proyecto.
type Consulta struct {
	Project   store.Project
	Org, Slug string // como van en la dirección
	Viewer    authz.Actor
	Objetivo  Objetivo
	Former    []string // nombres anteriores del archivo, del más reciente al más viejo
	// Dentro son las funciones y los tipos en los que caen las líneas preguntadas, para buscar quién los nombra.
	Dentro []string
}

// Paths son el nombre de ahora y los de antes.
func (c Consulta) Paths() []string { return append([]string{c.Objetivo.Path}, c.Former...) }

// ErrParcial es lo que devuelve un proveedor que llegó a su tope: lo que trae vale, pero hay más.
var ErrParcial = errors.New("fuentes: quedó sin mirar una parte")

// Proveedor es una clase de fuentes. Devuelve solo lo que Consulta.Viewer puede leer y recibe lo ya encontrado (los
// cambios que escribieron las líneas llevan a sus issues).
type Proveedor struct {
	Nombre string
	Buscar func(ctx context.Context, c Consulta, found []Fuente) ([]Fuente, error)
}

// Respuesta son las fuentes, ordenadas. Parcial nombra lo que no se llegó a mirar entero; nunca lo que no se puede leer.
type Respuesta struct {
	Objetivo Objetivo
	Fuentes  []Fuente
	Parcial  []string
}

// Reunir pregunta a los proveedores en orden y junta lo que dan: sin claves para quien no es miembro, sin repetidos, lo que
// más explica primero y, a igualdad, lo más nuevo.
func Reunir(ctx context.Context, c Consulta, providers ...Proveedor) (Respuesta, error) {
	res := Respuesta{Objetivo: c.Objetivo, Fuentes: []Fuente{}, Parcial: []string{}}
	limited, cancel := context.WithTimeout(ctx, wall)
	defer cancel()
	var found []Fuente
	for _, p := range providers {
		if limited.Err() != nil && ctx.Err() == nil {
			res.Parcial = append(res.Parcial, p.Nombre)
			continue
		}
		got, err := p.Buscar(limited, c, slices.Clone(found))
		var refused *jigd.Error
		switch {
		case err == nil:
		// Lo que jig se niega a dar deja esa fuente a medias; las demás valen.
		case errors.Is(err, ErrParcial), errors.As(err, &refused), ctx.Err() == nil && limited.Err() != nil:
			res.Parcial = append(res.Parcial, p.Nombre)
		default:
			return res, err
		}
		found = append(found, got...)
	}
	slices.SortStableFunc(found, func(a, b Fuente) int {
		// A igual relación, antes lo que pasó por las líneas preguntadas.
		return cmp.Or(cmp.Compare(a.Relacion, b.Relacion), cmp.Compare(flag(b.Tramo), flag(a.Tramo)), b.Fecha.Compare(a.Fecha))
	})
	seen := map[[2]string]bool{}
	for _, f := range found {
		key := [2]string{string(f.Clase), f.Ref}
		if seen[key] {
			continue
		}
		seen[key] = true
		if len(res.Fuentes) == Max {
			res.Parcial = append(res.Parcial, "limit")
			break
		}
		res.Fuentes = append(res.Fuentes, hide(ctx, c.Project.ID, f))
	}
	return res, nil
}

func flag(b bool) int {
	if b {
		return 1
	}
	return 0
}

// hide tapa en f todo lo que alguien escribió y recorta lo largo. Va después de quitar repetidos, que se miran por la Ref de
// verdad. Se tapa antes de recortar: media clave no la reconoce nadie.
func hide(ctx context.Context, project uuid.UUID, f Fuente) Fuente {
	mask := func(s string) string { return tapado.Para(ctx, project, s) }
	f.Titulo, f.Texto = cut(mask(f.Titulo), maxTitle), cut(mask(f.Texto), maxText)
	f.Ref, f.Autor = mask(f.Ref), mask(f.Autor)
	// Un enlace tapado no lleva a ningún sitio: mejor ninguno.
	if mask(f.URL) != f.URL {
		f.URL = ""
	}
	return f
}

// cut deja s en n bytes como mucho sin partir una letra.
func cut(s string, n int) string {
	if len(s) <= n {
		return s
	}
	n -= len("…")
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n] + "…"
}
