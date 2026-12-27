package estadisticas

import (
	"context"
	"encoding/csv"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// Cuánto se mira lo que entra (docs/diseno/ESTADISTICAS.md, «Revisión»). Una revisión de un agente se cuenta aparte: no vale
// como la de una persona. Nada va por persona.

// LandRevisado es un @N entrado en principal y quién lo miró. La revisión de su propio autor no cuenta.
type LandRevisado struct {
	En      time.Time
	Autor   Autoria
	Antes   bool      // una persona opinó en su propuesta antes de unirla
	Persona time.Time // primera revisión de una persona ya dentro; cero si no hay
	Agente  bool      // la miró algún agente
}

// PropuestaRevisada es una propuesta abierta en el periodo.
type PropuestaRevisada struct {
	Autor    Autoria
	Abierta  time.Time
	Unida    time.Time // cero si no se unió
	Persona  time.Time // primer veredicto de una persona que no la escribió
	AgenteEn time.Time // primer veredicto de un agente que no la escribió
	Aprobada time.Time // primera aprobación de una persona que no la escribió
	Agente   bool      // opinó algún agente que no la escribió
}

// Autoria dice de qué clase de cuenta es un cambio.
type Autoria int

const (
	SinCuenta Autoria = iota
	DePersona
	DeAgente
)

// Espera es la mediana y el percentil 90 de N tiempos.
type Espera struct {
	N       int
	Mediana time.Duration
	P90     time.Duration
}

// Semana son las propuestas abiertas en siete días del periodo y lo que tardaron las que ya se miraron o unieron.
type Semana struct {
	Desde         time.Time
	Abiertas      int
	HastaRevision Espera
	HastaUnir     Espera
}

// RevisionDeLands reparte los cambios entrados: AntesDeEntrar, Despues, SoloAgentes y Nadie suman Entraron.
type RevisionDeLands struct {
	Entraron      int
	AntesDeEntrar int
	Despues       int
	SoloAgentes   int
	Nadie         int
	HastaRevision Espera // de entrar a la primera revisión de una persona, en los de Despues
}

// RevisionDePropuestas son las abiertas en el periodo. SinNadie es que no opinó ni persona ni agente.
type RevisionDePropuestas struct {
	Abiertas         int
	ConPersona       int
	SoloAgentes      int
	SinNadie         int
	Unidas           int
	UnidasSinPersona int
	HastaRevision    Espera
	HastaAprobar     Espera
	HastaUnir        Espera
	HastaAgente      Espera // hasta el primer veredicto de un agente
}

// GrupoRevision es el total o una clase de autor.
type GrupoRevision struct {
	Clave      string // "total", "person", "agent" o "unlinked"
	Nombre     string
	Lands      RevisionDeLands
	Propuestas RevisionDePropuestas
}

// NombreIn es Nombre en el idioma de ctx.
func (g GrupoRevision) NombreIn(ctx context.Context) string {
	switch g.Clave {
	case "total":
		return textos.RevisionTroncoGrupoTotal.T(ctx)
	case "person":
		return textos.RevisionTroncoGrupoPersonas.T(ctx)
	case "agent":
		return textos.RevisionTroncoGrupoAgentes.T(ctx)
	case "unlinked":
		return textos.RevisionTroncoGrupoSinCuenta.T(ctx)
	}
	return g.Nombre
}

// Revision son las métricas de revisión y de reglas saltadas de un proyecto en un periodo.
type Revision struct {
	Desde  time.Time
	Total  GrupoRevision
	Grupos []GrupoRevision // persona, agente y sin cuenta, en ese orden

	SinCheck        int // entraron sin `check`
	EnCongelacion   int // entraron con una congelación en vigor
	Pases           int // pases de congelación concedidos
	EsperasSaltadas int // esperas de despliegue saltadas

	Semanas []Semana // las propuestas abiertas, de siete en siete días desde Desde

	Recortado bool
}

type acumulado struct {
	g                            GrupoRevision
	lands, propuestas, aprobadas []time.Duration
	unidas, agentes              []time.Duration
}

func espera(ds []time.Duration) Espera {
	if len(ds) == 0 {
		return Espera{}
	}
	slices.Sort(ds)
	m := ds[len(ds)/2]
	if len(ds)%2 == 0 {
		m = (ds[len(ds)/2-1] + m) / 2
	}
	// El percentil 90 es el primer tiempo que deja por debajo o igual al 90 % de los casos.
	return Espera{N: len(ds), Mediana: m, P90: ds[(len(ds)*9+9)/10-1]}
}

// PorSemanas reparte las propuestas abiertas entre desde y hasta en tramos de siete días; el último puede ser más corto.
func PorSemanas(desde, hasta time.Time, props []PropuestaRevisada) []Semana {
	const semana = 7 * 24 * time.Hour
	if !hasta.After(desde) {
		return nil
	}
	n := int((hasta.Sub(desde) + semana - 1) / semana)
	out := make([]Semana, n)
	revisadas, unidas := make([][]time.Duration, n), make([][]time.Duration, n)
	for i := range out {
		out[i].Desde = desde.Add(time.Duration(i) * semana)
	}
	for _, p := range props {
		if p.Abierta.Before(desde) {
			continue
		}
		i := min(int(p.Abierta.Sub(desde)/semana), n-1)
		out[i].Abiertas++
		if !p.Persona.IsZero() {
			revisadas[i] = append(revisadas[i], max(0, p.Persona.Sub(p.Abierta)))
		}
		if !p.Unida.IsZero() {
			unidas[i] = append(unidas[i], max(0, p.Unida.Sub(p.Abierta)))
		}
	}
	for i := range out {
		out[i].HastaRevision, out[i].HastaUnir = espera(revisadas[i]), espera(unidas[i])
	}
	return out
}

// Revisar reparte los cambios y las propuestas en el total y en cada clase de autor.
func Revisar(lands []LandRevisado, props []PropuestaRevisada) (total GrupoRevision, grupos []GrupoRevision) {
	acs := []*acumulado{
		{g: GrupoRevision{Clave: "total", Nombre: textos.RevisionTroncoGrupoTotal.En(idioma.ES)}},
		{g: GrupoRevision{Clave: "person", Nombre: textos.RevisionTroncoGrupoPersonas.En(idioma.ES)}},
		{g: GrupoRevision{Clave: "agent", Nombre: textos.RevisionTroncoGrupoAgentes.En(idioma.ES)}},
		{g: GrupoRevision{Clave: "unlinked", Nombre: textos.RevisionTroncoGrupoSinCuenta.En(idioma.ES)}},
	}
	de := func(a Autoria) []*acumulado {
		switch a {
		case DePersona:
			return []*acumulado{acs[0], acs[1]}
		case DeAgente:
			return []*acumulado{acs[0], acs[2]}
		}
		return []*acumulado{acs[0], acs[3]}
	}
	for _, l := range lands {
		for _, a := range de(l.Autor) {
			x := &a.g.Lands
			x.Entraron++
			switch {
			case l.Antes:
				x.AntesDeEntrar++
			case !l.Persona.IsZero():
				x.Despues++
				a.lands = append(a.lands, max(0, l.Persona.Sub(l.En)))
			case l.Agente:
				x.SoloAgentes++
			default:
				x.Nadie++
			}
		}
	}
	for _, p := range props {
		for _, a := range de(p.Autor) {
			x := &a.g.Propuestas
			x.Abiertas++
			switch {
			case !p.Persona.IsZero():
				x.ConPersona++
				a.propuestas = append(a.propuestas, max(0, p.Persona.Sub(p.Abierta)))
			case p.Agente:
				x.SoloAgentes++
			default:
				x.SinNadie++
			}
			if !p.Aprobada.IsZero() {
				a.aprobadas = append(a.aprobadas, max(0, p.Aprobada.Sub(p.Abierta)))
			}
			if !p.AgenteEn.IsZero() {
				a.agentes = append(a.agentes, max(0, p.AgenteEn.Sub(p.Abierta)))
			}
			if !p.Unida.IsZero() {
				x.Unidas++
				a.unidas = append(a.unidas, max(0, p.Unida.Sub(p.Abierta)))
				if p.Persona.IsZero() || p.Persona.After(p.Unida) {
					x.UnidasSinPersona++
				}
			}
		}
	}
	for _, a := range acs {
		a.g.Lands.HastaRevision = espera(a.lands)
		a.g.Propuestas.HastaRevision = espera(a.propuestas)
		a.g.Propuestas.HastaAprobar = espera(a.aprobadas)
		a.g.Propuestas.HastaUnir = espera(a.unidas)
		a.g.Propuestas.HastaAgente = espera(a.agentes)
	}
	return acs[0].g, []GrupoRevision{acs[1].g, acs[2].g, acs[3].g}
}

// CargarRevision lee las métricas de revisión de project desde `desde`. Que quien mira sea miembro es cosa de quien llama.
func CargarRevision(ctx context.Context, q store.Querier, project uuid.UUID, desde time.Time) (Revision, error) {
	r := Revision{Desde: desde}
	cuando := pgtype.Timestamptz{Time: desde, Valid: true}
	filas, err := q.MetricasRevisionLands(ctx, store.MetricasRevisionLandsParams{ProjectID: project, Desde: cuando, Tope: TopeCambios})
	if err != nil {
		return r, fmt.Errorf("revisión: tronco: %w", err) // idioma: no (va al registro)
	}
	lands := make([]LandRevisado, len(filas))
	txs := make([]int64, len(filas))
	indice := make(map[int64]int, len(filas))
	for i, f := range filas {
		lands[i].En = time.UnixMilli(f.EntradoMs)
		txs[i] = f.Tx
		indice[f.Tx] = i
		if f.Congelado {
			r.EnCongelacion++
		}
		if f.SinCheck {
			r.SinCheck++
		}
	}
	autores := make([]uuid.UUID, len(filas))
	if len(txs) > 0 {
		as, err := q.MetricasRevisionAutores(ctx, store.MetricasRevisionAutoresParams{ProjectID: project, Txs: txs})
		if err != nil {
			return r, fmt.Errorf("revisión: autores: %w", err) // idioma: no (va al registro)
		}
		for _, a := range as {
			i := indice[a.Tx]
			autores[i] = a.AutorID
			lands[i].Autor = autoria(a.Agente)
		}
		notas, err := q.MetricasRevisionNotas(ctx, store.MetricasRevisionNotasParams{ProjectID: project, Txs: txs})
		if err != nil {
			return r, fmt.Errorf("revisión: notas: %w", err) // idioma: no (va al registro)
		}
		for _, n := range notas {
			i := indice[n.Tx]
			if n.RevisorID != uuid.Nil && n.RevisorID == autores[i] {
				continue
			}
			if n.Agente {
				lands[i].Agente = true
				continue
			}
			if t := time.UnixMilli(n.Ms); lands[i].Persona.IsZero() || t.Before(lands[i].Persona) {
				lands[i].Persona = t
			}
		}
	}

	ps, err := q.MetricasRevisionPropuestas(ctx, store.MetricasRevisionPropuestasParams{ProjectID: project, Desde: cuando, Txs: txs, Tope: TopeCambios})
	if err != nil {
		return r, fmt.Errorf("revisión: propuestas: %w", err) // idioma: no (va al registro)
	}
	r.Recortado = len(filas) == TopeCambios || len(ps) == TopeCambios
	todas := make([]PropuestaRevisada, len(ps))
	ids := make([]uuid.UUID, len(ps))
	porID := make(map[uuid.UUID]int, len(ps))
	for i, p := range ps {
		ids[i] = p.ID
		porID[p.ID] = i
		todas[i] = PropuestaRevisada{Autor: autoria(p.Agente), Abierta: time.UnixMilli(p.CreadaMs)}
		if p.UnidaMs > 0 {
			todas[i].Unida = time.UnixMilli(p.UnidaMs)
		}
	}
	if len(ids) > 0 {
		vs, err := q.MetricasRevisionVeredictos(ctx, store.MetricasRevisionVeredictosParams{ProjectID: project, Ids: ids})
		if err != nil {
			return r, fmt.Errorf("revisión: veredictos: %w", err) // idioma: no (va al registro)
		}
		for _, v := range vs {
			i := porID[v.ProposalID]
			if v.RevisorID == ps[i].AutorID {
				continue
			}
			if v.Agente {
				todas[i].Agente = true
				if t := time.UnixMilli(v.Ms); todas[i].AgenteEn.IsZero() || t.Before(todas[i].AgenteEn) {
					todas[i].AgenteEn = t
				}
				// Sobre el cambio que entró, la opinión de un agente también es haberlo mirado.
				if j, hay := indice[ps[i].UnidaTx]; hay && ps[i].EnPrincipal {
					lands[j].Agente = true
				}
				continue
			}
			t := time.UnixMilli(v.Ms)
			if todas[i].Persona.IsZero() || t.Before(todas[i].Persona) {
				todas[i].Persona = t
			}
			if v.Aprueba && (todas[i].Aprobada.IsZero() || t.Before(todas[i].Aprobada)) {
				todas[i].Aprobada = t
			}
		}
	}
	abiertas := make([]PropuestaRevisada, 0, len(todas))
	for i, p := range todas {
		if j, hay := indice[ps[i].UnidaTx]; hay && ps[i].EnPrincipal && !p.Persona.IsZero() && !p.Persona.After(p.Unida) {
			lands[j].Antes = true
		}
		if !p.Abierta.Before(desde) {
			abiertas = append(abiertas, p)
		}
	}

	saltos, err := q.MetricasRevisionSaltos(ctx, store.MetricasRevisionSaltosParams{ProjectID: project, Desde: cuando})
	if err != nil {
		return r, fmt.Errorf("revisión: saltos: %w", err) // idioma: no (va al registro)
	}
	r.Pases, r.EsperasSaltadas = int(saltos.Pases), int(saltos.Esperas)
	r.Total, r.Grupos = Revisar(lands, abiertas)
	r.Semanas = PorSemanas(desde, time.Now(), abiertas)
	return r, nil
}

func autoria(agente bool) Autoria {
	if agente {
		return DeAgente
	}
	return DePersona
}

var cabeceraRevisionCSV = []string{"autores", "entraron", "vistos_antes", "vistos_despues", "solo_agentes", "sin_revisar",
	"mediana_segundos_hasta_revision", "propuestas", "propuestas_con_persona", "propuestas_solo_agentes", "propuestas_sin_revisar",
	"unidas", "unidas_sin_persona", "mediana_segundos_primera_revision", "mediana_segundos_hasta_aprobar",
	"p90_segundos_hasta_revision", "p90_segundos_primera_revision", "p90_segundos_hasta_aprobar", "mediana_segundos_hasta_unir",
	"p90_segundos_hasta_unir", "mediana_segundos_primera_revision_agente", "p90_segundos_primera_revision_agente",
	"sin_check", "en_congelacion", "pases_de_congelacion", "esperas_de_despliegue_saltadas"}

// EscribirRevisionCSV escribe una fila por clase de autor; las reglas saltadas solo van en la del total.
func EscribirRevisionCSV(w io.Writer, r Revision) error {
	cw := csv.NewWriter(w)
	if err := cw.Write(cabeceraRevisionCSV); err != nil {
		return err
	}
	seg := func(e Espera) string {
		if e.N == 0 {
			return ""
		}
		return strconv.FormatInt(int64(e.Mediana/time.Second), 10)
	}
	alto := func(e Espera) string {
		if e.N == 0 {
			return ""
		}
		return strconv.FormatInt(int64(e.P90/time.Second), 10)
	}
	n := strconv.Itoa
	for _, g := range append([]GrupoRevision{r.Total}, r.Grupos...) {
		l, p := g.Lands, g.Propuestas
		fila := []string{g.Clave, n(l.Entraron), n(l.AntesDeEntrar), n(l.Despues), n(l.SoloAgentes), n(l.Nadie), seg(l.HastaRevision),
			n(p.Abiertas), n(p.ConPersona), n(p.SoloAgentes), n(p.SinNadie), n(p.Unidas), n(p.UnidasSinPersona), seg(p.HastaRevision), seg(p.HastaAprobar),
			alto(l.HastaRevision), alto(p.HastaRevision), alto(p.HastaAprobar), seg(p.HastaUnir), alto(p.HastaUnir), seg(p.HastaAgente), alto(p.HastaAgente),
			"", "", "", ""}
		if g.Clave == "total" {
			copy(fila[len(fila)-4:], []string{n(r.SinCheck), n(r.EnCongelacion), n(r.Pases), n(r.EsperasSaltadas)})
		}
		if err := cw.Write(fila); err != nil {
			return err
		}
	}
	cw.Flush()
	return cw.Error()
}

// ServirRevisionCSV responde el CSV ya escrito. nombre sale de los identificadores de la organización y el proyecto.
func ServirRevisionCSV(w http.ResponseWriter, nombre string, datos []byte, recortado bool, now time.Time) {
	h := w.Header()
	h.Set("Content-Type", "text/csv; charset=utf-8")
	h.Set("Content-Disposition", fmt.Sprintf(`attachment; filename="revision-%s-%s.csv"`, nombre, now.UTC().Format("20060102")))
	h.Set("Cache-Control", "no-store")
	h.Set("X-Jighub-Truncado", strconv.FormatBool(recortado))
	_, _ = io.WriteString(w, "\xEF\xBB\xBF") // para que Excel lea bien las tildes
	_, _ = w.Write(datos)
}
