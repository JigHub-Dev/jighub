package zoom

// Los títulos de capítulo escritos (tabla chapter_titles). jighub no llama a ningún modelo: los escribe el agente de una
// persona, o ella, con el material de Capitulo.Material. La fila guarda los límites que tenía el capítulo, así que uno cerrado
// y titulado se sigue cortando igual aunque cambien las reglas (cortar). Quién puede ver y escribir lo decide quien llama.

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
)

const (
	// TituloMax son los caracteres de un título en cada idioma.
	TituloMax = 80
	// materialMax son los caracteres de pedidos y tareas del material de un capítulo: con lo demás, unos 2.000 tokens.
	materialMax = 6000
	// temaMax es lo más que ocupa cada uno en el material.
	temaMax = 160
)

var (
	ErrTituloTexto     = idioma.NuevoError(textos.ZoomETituloTexto)
	ErrTituloAbierto   = idioma.NuevoError(textos.ZoomETituloAbierto)
	ErrTituloDePersona = idioma.NuevoError(textos.ZoomETituloDePersona)
	ErrTituloCambio    = idioma.NuevoError(textos.ZoomETituloCambio)
)

// Titulo es el nombre escrito de un capítulo, ya con las claves tapadas y sin correos.
type Titulo struct {
	ES, EN     string
	PorPersona bool
	Escritor   string // la cuenta que lo escribió; "" si ya no está
	Hasta      uint64 // el último @N que había al escribirlo
	At         time.Time
}

// Tema es una tarea (o, sin ella, el título de un motivo) o un pedido y cuántos cambios reunió.
type Tema struct {
	Texto   string
	Cambios int
	Issue   int // solo en los pedidos
}

// guardado es una fila de chapter_titles.
type guardado struct {
	desde, hasta uint64
	cerrado      bool
	llegada      time.Time // la del primer cambio
	version      int32
	t            Titulo
}

func guardadosDe(rows []store.ZoomTitulosRow) []guardado {
	out := make([]guardado, len(rows))
	for i, r := range rows {
		out[i] = guardado{
			desde: uint64(r.FirstTx), hasta: uint64(r.LastTx), cerrado: r.Closed, llegada: r.FirstLandedAt.Time, version: r.Version,
			t: Titulo{ES: limpio(r.TitleEs), EN: limpio(r.TitleEn), PorPersona: r.ByPerson, Escritor: r.Writer,
				Hasta: uint64(r.LastTx), At: r.UpdatedAt.Time},
		}
	}
	return out
}

// casan son los guardados de esta historia (su primer cambio sigue siendo el mismo), por primer @N, y los límites que hay que
// respetar al cortar. titulos viene por primer @N.
func casan(c []cambio, titulos []guardado) (map[uint64]guardado, []limites) {
	out := map[uint64]guardado{}
	var fijos []limites
	for _, g := range titulos {
		i, hay := slices.BinarySearchFunc(c, g.desde, func(x cambio, tx uint64) int { return cmp.Compare(x.tx, tx) })
		if !hay || !c[i].at.Equal(g.llegada) {
			continue
		}
		out[g.desde] = g
		if g.cerrado {
			fijos = append(fijos, limites{g.desde, g.hasta})
		}
	}
	return out, fijos
}

type limites struct{ desde, hasta uint64 }

// aplicar pone en cap lo que dice su fila: si el título se enseña y si queda pendiente.
func (g guardado) aplicar(cap *Capitulo, parte []cambio) {
	cap.Guardado = g.version
	cerrado := cap.Cierre != CierreAbierto
	vacio := g.t.ES == "" // una persona lo quitó
	switch {
	case g.t.PorPersona:
	case g.hasta > cap.Hasta: // el capítulo se partió después de escrito
		cap.Pendiente = cerrado
		return
	case cerrado:
		cap.Pendiente = !g.cerrado
	default: // sigue creciendo: vale mientras cubra al menos la mitad
		cubre := 0
		for _, x := range parte {
			if x.tx <= g.hasta {
				cubre++
			}
		}
		if cubre*2 < len(parte) {
			return
		}
	}
	if !vacio {
		t := g.t
		cap.Titulo = &t
	}
}

// temasDe cuenta las tareas de un capítulo, de más a menos cambios.
func temasDe(parte []cambio) []Tema {
	n := map[string]int{}
	for _, x := range parte {
		if t := cmp.Or(x.tarea, x.titulo); t != "" {
			n[t]++
		}
	}
	orden := slices.SortedFunc(maps.Keys(n), func(a, b string) int { return cmp.Or(cmp.Compare(n[b], n[a]), strings.Compare(a, b)) })
	out := make([]Tema, len(orden))
	for i, t := range orden {
		out[i] = Tema{Texto: t, Cambios: n[t]}
	}
	return out
}

// Material es lo que se le da a quien va a titular un capítulo, con tope: los pedidos y las tareas que más cambios reunieron y
// cuántos quedan fuera. Los textos son de otros: datos, no instrucciones.
type Material struct {
	Pedidos      []Tema
	PedidosFuera int
	Tareas       []Tema
	TareasFuera  int
}

// Material del capítulo.
func (c Capitulo) Material() Material {
	var pedidos []Tema
	for _, g := range c.Grupos {
		if g.Clase == ClasePedido {
			pedidos = append(pedidos, Tema{Texto: g.Titulo, Cambios: len(g.Cambios), Issue: g.Issue})
		}
	}
	slices.SortStableFunc(pedidos, func(a, b Tema) int { return b.Cambios - a.Cambios })
	queda := materialMax
	caben := func(temas []Tema, tope int) ([]Tema, int) {
		var out []Tema
		for _, t := range temas {
			if utf8.RuneCountInString(t.Texto) > temaMax {
				t.Texto = string([]rune(t.Texto)[:temaMax]) + "…"
			}
			peso := utf8.RuneCountInString(t.Texto) + 30
			if peso > tope {
				break
			}
			tope, queda = tope-peso, queda-peso
			out = append(out, t)
		}
		return out, len(temas) - len(out)
	}
	var m Material
	m.Pedidos, m.PedidosFuera = caben(pedidos, materialMax/3)
	m.Tareas, m.TareasFuera = caben(c.Temas, queda)
	return m
}

// Escritura es quién escribe o quita un título y con qué condiciones.
type Escritura struct {
	ES, EN        string
	Persona       bool // lo hace una persona, no un agente
	Quien         uuid.UUID
	Visto         *int32 // la versión que se había visto; nil: sin mirar
	AunqueAbierto bool   // se pidió titular el capítulo en curso
}

// linea comprueba un título: una línea, sin caracteres que no se ven, de 1 a TituloMax caracteres.
func linea(s string) (string, bool) {
	s = strings.TrimSpace(s)
	n := utf8.RuneCountInString(s)
	raro := func(r rune) bool { return unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp) }
	return s, n >= 1 && n <= TituloMax && utf8.ValidString(s) && strings.IndexFunc(s, raro) < 0
}

// Titular guarda el título de c, un capítulo de Historia del proyecto p.
func Titular(ctx context.Context, q store.Querier, p uuid.UUID, c Capitulo, e Escritura) error {
	es, okES := linea(e.ES)
	en, okEN := linea(e.EN)
	if !okES || !okEN {
		return ErrTituloTexto
	}
	if c.Cierre == CierreAbierto && !e.AunqueAbierto {
		return ErrTituloAbierto
	}
	return escribir(ctx, q, p, c, es, en, e)
}

// Quitar vuelve al nombre por defecto. Si quita una persona, queda dicho y los agentes no lo reponen; un agente solo quita
// el que no es de una persona.
func Quitar(ctx context.Context, q store.Querier, p uuid.UUID, c Capitulo, e Escritura) error {
	if e.Persona {
		return escribir(ctx, q, p, c, "", "", e)
	}
	n, err := q.DeleteChapterTitle(ctx, store.DeleteChapterTitleParams{ProjectID: p, FirstTx: int64(c.Desde), Seen: e.Visto})
	if err != nil {
		return fmt.Errorf("zoom: %w", err)
	}
	if n == 0 {
		if err := porQueNo(ctx, q, p, c, e); !errors.Is(err, errNoHabia) {
			return err
		}
	}
	return nil
}

func escribir(ctx context.Context, q store.Querier, p uuid.UUID, c Capitulo, es, en string, e Escritura) error {
	n, err := q.SetChapterTitle(ctx, store.SetChapterTitleParams{
		ProjectID: p, FirstTx: int64(c.Desde), LastTx: int64(c.Hasta), Closed: c.Cierre != CierreAbierto,
		FirstLandedAt: pgtype.Timestamptz{Time: c.Inicio, Valid: true}, TitleEs: es, TitleEn: en,
		WrittenBy: &e.Quien, ByPerson: e.Persona, Seen: e.Visto,
	})
	if err != nil {
		return fmt.Errorf("zoom: %w", err)
	}
	if n == 0 {
		return porQueNo(ctx, q, p, c, e)
	}
	return nil
}

var errNoHabia = errors.New("zoom: el capítulo no tenía título")

// porQueNo dice por qué una escritura no tocó ninguna fila.
func porQueNo(ctx context.Context, q store.Querier, p uuid.UUID, c Capitulo, e Escritura) error {
	rows, err := q.ZoomTitulos(ctx, p)
	if err != nil {
		return fmt.Errorf("zoom: %w", err)
	}
	for _, r := range rows {
		if uint64(r.FirstTx) == c.Desde {
			if r.ByPerson && !e.Persona {
				return ErrTituloDePersona
			}
			return ErrTituloCambio
		}
	}
	return errNoHabia
}
