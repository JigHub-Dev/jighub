package estadisticas

// Qué propuestas llevan más esperando y a quién esperan (docs/diseno/ESTADISTICAS.md, «Revisión»). Sale de lo que consta hoy:
// la retención de una zona, los cambios pedidos, las revisiones pedidas sin contestar y los vistos buenos. Tres consultas,
// sea cual sea el número de propuestas. Que quien mira sea miembro es cosa de quien llama.

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"

	"jighub/internal/store"
)

// Por qué se espera a alguien.
const (
	EsperaZona    = "zone"     // retenida por una zona protegida: la decide quien puede aprobarla
	EsperaAutor   = "author"   // le pidieron cambios sobre la versión actual
	EsperaRevisor = "reviewer" // le pidieron revisar y no contestó, o hay versión nueva desde que pidió cambios
	EsperaUnir    = "merge"    // tiene los vistos buenos: falta unirla
	EsperaAlguien = "anyone"   // nadie en concreto: falta que alguien la mire
)

const (
	// TopeParadas son las propuestas abiertas que se miran, las más antiguas primero.
	TopeParadas = 500
	// MaxEsperando son las que se devuelven; las cuentas son de todas las miradas.
	MaxEsperando = 20
)

// Turno es a quién se espera. Cuenta va vacía y Clase es SinCuenta cuando no es nadie en concreto.
type Turno struct {
	Papel  string
	Cuenta string
	Clase  Autoria
	Desde  time.Time
}

// Opinion es el veredicto vigente de una cuenta que no escribió la propuesta.
type Opinion struct {
	Cuenta    string
	Clase     Autoria
	Version   int
	Cambios   bool // pide cambios; si no, aprueba
	Vinculado bool // puso algo en la propuesta: su visto bueno no cuenta
	En        time.Time
}

// Pedida es una revisión pedida y sin contestar.
type Pedida struct {
	Cuenta string
	Clase  Autoria
	En     time.Time
}

// PropuestaParada es una propuesta abierta y lista, con lo que hace falta para saber a quién espera.
type PropuestaParada struct {
	Numero        int
	Titulo        string
	Autor         string
	Clase         Autoria
	Version       int
	Abierta       time.Time
	VersionDesde  time.Time // cuándo llegó la versión actual
	Retenida      bool
	RetenidaDesde time.Time
	Opiniones     []Opinion
	Pedidas       []Pedida
}

// Parada es una propuesta que espera: Desde es el turno que más lleva.
type Parada struct {
	Numero  int
	Titulo  string
	Autor   string
	Clase   Autoria
	Version int
	Abierta time.Time
	Desde   time.Time
	Turnos  []Turno
}

// Esperando son las que más llevan y a quién esperan las abiertas y listas. Una puede esperar a la vez a una persona y a un
// agente: cuenta en las dos cifras.
type Esperando struct {
	Abiertas   int
	APersonas  int
	AAgentes   int
	ANadie     int // falta que alguien la mire o la una
	Propuestas []Parada
	Recortado  bool
}

// AQuien dice a quién espera p. vistos son los vistos buenos que pide el proyecto para unir (0 si no pide).
func AQuien(p PropuestaParada, vistos int) []Turno {
	version := p.VersionDesde
	if version.IsZero() {
		version = p.Abierta
	}
	if p.Retenida {
		desde := p.RetenidaDesde
		if desde.IsZero() {
			desde = version
		}
		return []Turno{{Papel: EsperaZona, Clase: DePersona, Desde: desde}}
	}
	var out []Turno
	var cambios time.Time
	var aprobadas []time.Time
	ya := map[string]bool{}
	for _, o := range p.Opiniones {
		switch {
		case o.Cambios && o.Version >= p.Version:
			if cambios.IsZero() || o.En.Before(cambios) {
				cambios = o.En
			}
		case o.Cambios:
			ya[o.Cuenta] = true
			out = append(out, Turno{Papel: EsperaRevisor, Cuenta: o.Cuenta, Clase: o.Clase, Desde: version})
		case o.Clase == DePersona && !o.Vinculado:
			aprobadas = append(aprobadas, o.En)
		}
	}
	if !cambios.IsZero() {
		out = append(out, Turno{Papel: EsperaAutor, Cuenta: p.Autor, Clase: p.Clase, Desde: cambios})
	}
	for _, x := range p.Pedidas {
		if !ya[x.Cuenta] {
			out = append(out, Turno{Papel: EsperaRevisor, Cuenta: x.Cuenta, Clase: x.Clase, Desde: x.En})
		}
	}
	if len(out) > 0 {
		slices.SortStableFunc(out, func(a, b Turno) int { return a.Desde.Compare(b.Desde) })
		return out
	}
	if need := max(vistos, 1); len(aprobadas) >= need {
		slices.SortFunc(aprobadas, time.Time.Compare)
		return []Turno{{Papel: EsperaUnir, Desde: aprobadas[need-1]}}
	}
	// Sin que nadie haya opinado espera desde que se abrió: una versión nueva no la pone al final de la fila.
	desde := version
	if len(p.Opiniones) == 0 {
		desde = p.Abierta
	}
	return []Turno{{Papel: EsperaAlguien, Desde: desde}}
}

// Resumir ordena por lo que más lleva parado y cuenta a quién se espera.
func Resumir(ps []PropuestaParada, vistos int) Esperando {
	r := Esperando{Abiertas: len(ps), Propuestas: []Parada{}}
	for _, p := range ps {
		turnos := AQuien(p, vistos)
		var persona, agente, nadie bool
		for _, t := range turnos {
			switch t.Clase {
			case DePersona:
				persona = true
			case DeAgente:
				agente = true
			default:
				nadie = true
			}
		}
		if persona {
			r.APersonas++
		}
		if agente {
			r.AAgentes++
		}
		if nadie {
			r.ANadie++
		}
		r.Propuestas = append(r.Propuestas, Parada{Numero: p.Numero, Titulo: p.Titulo, Autor: p.Autor, Clase: p.Clase,
			Version: p.Version, Abierta: p.Abierta, Desde: turnos[0].Desde, Turnos: turnos})
	}
	slices.SortFunc(r.Propuestas, func(a, b Parada) int {
		return cmp.Or(a.Desde.Compare(b.Desde), cmp.Compare(a.Numero, b.Numero))
	})
	if len(r.Propuestas) > MaxEsperando {
		r.Propuestas = r.Propuestas[:MaxEsperando]
	}
	return r
}

// CargarEsperando lee a quién esperan las propuestas abiertas y listas de project.
func CargarEsperando(ctx context.Context, q store.Querier, project uuid.UUID, vistos int) (Esperando, error) {
	filas, err := q.MetricasEsperaPropuestas(ctx, store.MetricasEsperaPropuestasParams{ProjectID: project, Tope: TopeParadas})
	if err != nil {
		return Esperando{}, fmt.Errorf("esperas: propuestas: %w", err)
	}
	ps := make([]PropuestaParada, len(filas))
	ids := make([]uuid.UUID, len(filas))
	numeros := make([]int32, len(filas))
	porID := make(map[uuid.UUID]int, len(filas))
	porNumero := make(map[int32]int, len(filas))
	for i, f := range filas {
		ids[i], numeros[i] = f.ID, f.Numero
		porID[f.ID], porNumero[f.Numero] = i, i
		ps[i] = PropuestaParada{Numero: int(f.Numero), Titulo: f.Titulo, Autor: f.Autor, Clase: autoria(f.Agente), Version: int(f.Rev),
			Abierta: time.UnixMilli(f.CreadaMs), Retenida: f.Retenida}
		if f.VersionMs > 0 {
			ps[i].VersionDesde = time.UnixMilli(f.VersionMs)
		}
		if f.RetenidaMs > 0 {
			ps[i].RetenidaDesde = time.UnixMilli(f.RetenidaMs)
		}
	}
	if len(filas) > 0 {
		vs, err := q.ListLatestProposalVerdicts(ctx, store.ListLatestProposalVerdictsParams{ProjectID: project, ProposalIds: ids})
		if err != nil {
			return Esperando{}, fmt.Errorf("esperas: veredictos: %w", err)
		}
		for _, v := range vs {
			i := porID[v.ProposalID]
			if v.ClosedAt.Valid || v.ReviewerID == filas[i].AutorID {
				continue
			}
			ps[i].Opiniones = append(ps[i].Opiniones, Opinion{Cuenta: v.Handle, Clase: autoria(v.Kind == "agent"), Version: int(v.Rev),
				Cambios: v.Verdict == "request_changes", Vinculado: v.Related, En: v.CreatedAt.Time})
		}
		pedidas, err := q.MetricasEsperaPedidas(ctx, store.MetricasEsperaPedidasParams{ProjectID: project, Numeros: numeros})
		if err != nil {
			return Esperando{}, fmt.Errorf("esperas: revisiones pedidas: %w", err)
		}
		for _, x := range pedidas {
			i := porNumero[x.Numero]
			ps[i].Pedidas = append(ps[i].Pedidas, Pedida{Cuenta: x.Revisor, Clase: autoria(x.Agente), En: time.UnixMilli(x.Ms)})
		}
	}
	r := Resumir(ps, vistos)
	r.Recortado = len(filas) == TopeParadas
	return r, nil
}
