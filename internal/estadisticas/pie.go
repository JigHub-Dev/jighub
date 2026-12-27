package estadisticas

// Qué agente conviene en un proyecto: lo que cada uno declaró haber gastado y cuánto de lo que entró sigue en pie a los 7 y a
// los 30 días. Son cuentas sueltas, sin nota que las junte y en orden alfabético: no es una clasificación. Todo lo que sale de
// aquí es de los miembros del proyecto; comprobarlo es de quien llama.

import (
	"context"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/deployments"
	"jighub/internal/store"
)

const (
	// VentanaPie son los días de cambios y de gasto que se miran.
	VentanaPie = 90
	// PocosDatos es de cuántos cambios con el plazo cumplido hacia abajo la cuenta dice poco.
	PocosDatos = 10
)

// PlazoPie son los cambios que ya cumplieron un plazo, cuántos seguían en pie al cumplirlo y lo que se declaró gastado en
// ellos (Tokens). Declarados son los que tienen gasto declarado: solo con ellos se comparan los gastos de dos agentes.
type PlazoPie struct {
	Medidos, EnPie              int
	Declarados, DeclaradosEnPie int
	Tokens                      int64
}

// PorEnPie es lo gastado por cada cambio que sigue en pie, contando solo los que tienen gasto declarado (los demás bajarían
// la cuenta de quien declara a medias); 0 si son pocos o ninguno sigue en pie.
func (p PlazoPie) PorEnPie() int64 {
	if p.Declarados < PocosDatos || p.DeclaradosEnPie == 0 {
		return 0
	}
	return p.Tokens / int64(p.DeclaradosEnPie)
}

// Pocos dice si hay tan pocos cambios medidos que la proporción no dice nada.
func (p PlazoPie) Pocos() bool { return p.Medidos < PocosDatos }

// AgentePie son las cuentas de un agente.
type AgentePie struct {
	Nombre  string
	Cambios int   // lands del periodo, hayan cumplido o no un plazo
	Tokens  int64 // lo que declaró en el periodo, con @N o sin él
	A7, A30 PlazoPie
}

// EnPie es el informe de un proyecto.
type EnPie struct {
	Agentes   []AgentePie
	Recortado bool // había más de TopeCambios lands en el periodo
}

// CambioPie es un land de un agente y lo que declaró gastado en él.
type CambioPie struct {
	Tx     int64
	Agente string
	En     time.Time
	Tokens int64
}

// VueltaPie es una reversión: el @N Tx, que entró en En, deshace el @N DeTx.
type VueltaPie struct {
	Tx, DeTx int64
	En       time.Time
}

// MedirPie calcula las cuentas. vueltas va de la más nueva a la más vieja. Un cambio está en pie a los N días si, contando
// solo las reversiones entradas hasta entonces, no está deshecho: revertir la reversión lo devuelve.
func MedirPie(cambios []CambioPie, vueltas []VueltaPie, gasto map[string]int64, now time.Time) []AgentePie {
	rows := make([]store.RevertsFromRow, len(vueltas))
	tocados := map[int64]bool{}
	for i, v := range vueltas {
		of := v.DeTx
		rows[i] = store.RevertsFromRow{Tx: v.Tx, OfTx: &of}
		tocados[of] = true
	}
	por := map[string]*AgentePie{}
	de := func(nombre string) *AgentePie {
		a := por[nombre]
		if a == nil {
			a = &AgentePie{Nombre: nombre}
			por[nombre] = a
		}
		return a
	}
	medir := func(p *PlazoPie, c CambioPie, dias int) {
		fin := c.En.AddDate(0, 0, dias)
		if fin.After(now) {
			return
		}
		p.Medidos++
		p.Tokens += c.Tokens
		declarado := 0
		if c.Tokens > 0 {
			declarado = 1
		}
		p.Declarados += declarado
		if tocados[c.Tx] {
			// El tronco es lineal: las reversiones entradas hasta fin son las de @N hasta la más nueva de ellas.
			i := slices.IndexFunc(vueltas, func(v VueltaPie) bool { return !v.En.After(fin) })
			if i >= 0 && deployments.Undone(rows, uint64(c.Tx), min(uint64(vueltas[i].Tx), math.MaxInt64)) {
				return
			}
		}
		p.EnPie++
		p.DeclaradosEnPie += declarado
	}
	for _, c := range cambios {
		a := de(c.Agente)
		a.Cambios++
		medir(&a.A7, c, 7)
		medir(&a.A30, c, 30)
	}
	for nombre, tokens := range gasto {
		if tokens > 0 {
			de(nombre).Tokens = tokens
		}
	}
	out := make([]AgentePie, 0, len(por))
	for _, a := range por {
		out = append(out, *a)
	}
	slices.SortFunc(out, func(a, b AgentePie) int { return strings.Compare(a.Nombre, b.Nombre) })
	return out
}

// CargarPie lee lo de project en los últimos VentanaPie días.
func CargarPie(ctx context.Context, q store.Querier, project uuid.UUID, now time.Time) (EnPie, error) {
	var out EnPie
	desde := now.UTC().AddDate(0, 0, -VentanaPie)
	filas, err := q.PieCambios(ctx, store.PieCambiosParams{ProjectID: project, Since: pgtype.Timestamptz{Time: desde, Valid: true}, Tope: TopeCambios})
	if err != nil {
		return out, fmt.Errorf("en pie: cambios: %w", err) // idioma: no
	}
	cambios := make([]CambioPie, len(filas))
	var vueltas []VueltaPie
	if len(filas) > 0 {
		oldest := filas[0].Tx
		for i, f := range filas {
			cambios[i] = CambioPie{Tx: f.Tx, Agente: f.Agente, En: f.LandedAt.Time, Tokens: f.Tokens}
			oldest = min(oldest, f.Tx)
		}
		rs, err := q.PieVueltas(ctx, store.PieVueltasParams{ProjectID: project, Desde: oldest})
		if err != nil {
			return out, fmt.Errorf("en pie: reversiones: %w", err) // idioma: no
		}
		for _, r := range rs {
			vueltas = append(vueltas, VueltaPie{Tx: r.Tx, DeTx: r.OfTx, En: r.LandedAt.Time})
		}
	}
	gs, err := q.PieGasto(ctx, store.PieGastoParams{ProjectID: project, Since: pgtype.Date{Time: desde, Valid: true}})
	if err != nil {
		return out, fmt.Errorf("en pie: gasto: %w", err) // idioma: no
	}
	gasto := map[string]int64{}
	for _, g := range gs {
		gasto[g.Agente] = g.Tokens
	}
	out.Agentes = MedirPie(cambios, vueltas, gasto, now)
	out.Recortado = len(filas) == TopeCambios
	return out, nil
}
