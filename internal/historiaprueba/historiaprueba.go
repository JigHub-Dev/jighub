// Package historiaprueba arma la historia de una prueba solo con lo que jig guarda de verdad
// (docs/diseno/HISTORIA-DE-UNA-PRUEBA.md). Lo usan la web y la API, que ya comprobaron quién puede leer.
//
// jig no guarda una historia por prueba: lo que hay se junta de `verify_status` (cuentas, reversiones, incidentes, reintentos),
// de `runs` (corridas, sin nombres de prueba) y de `tests` (que sí los da para las corridas rojas desde el último verde).
package historiaprueba

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"jighub/internal/jigd"
)

const (
	// JigDa es cuántas entradas da `verify_status` de cada lista: las cuentas de 20 pruebas (en orden alfabético), 20
	// reversiones, 20 incidentes cerrados y 20 reintentos.
	JigDa = 20
	// MaxCorridas son las corridas que se leen; MaxPuntas, las puntas rojas de las que se piden las pruebas.
	MaxCorridas = 100
	MaxPuntas   = 20
	// MaxNombre es el largo de un nombre de prueba que se acepta.
	MaxNombre = 500
)

// Estados de una prueba.
const (
	Falla    = "failing"         // hay algo abierto que la nombra, o la corrida más nueva la vio fallar
	EnRacha  = "red_since_green" // falló en una corrida roja desde el último verde, pero no en la más nueva
	SinRojo  = "not_seen_red"    // jig la recuerda, pero nada rojo ahora la nombra
	NoConsta = "unknown"         // nada de lo que jig entrega la nombra
)

// Jig es lo que hace falta de jig además de `verify_status`.
type Jig interface {
	Runs(ctx context.Context, project string, limit int, before uint64) (jigd.Runs, error)
	Tests(ctx context.Context, project string, tx uint64) (jigd.Coverage, error)
}

// NombreValido dice si s puede ser el nombre de una prueba.
func NombreValido(s string) bool {
	return s != "" && len(s) <= MaxNombre && utf8.ValidString(s) && !strings.ContainsRune(s, 0)
}

// Nombra dice si la etiqueta de jig (`paquete::nombre` o `nombre`) es la prueba pedida, entera o sin el paquete.
func Nombra(etiqueta, pedida string) bool {
	return etiqueta == pedida || strings.HasSuffix(etiqueta, "::"+pedida)
}

// Etiqueta es como jig nombra un fallo en el resto de sus listas.
func Etiqueta(f jigd.TestFailure) string {
	if f.Package == "" {
		return f.Test
	}
	return f.Package + "::" + f.Test
}

func nombraAlguna(etiquetas []string, pedida string) bool {
	return slices.ContainsFunc(etiquetas, func(e string) bool { return Nombra(e, pedida) })
}

// CorridaRoja es una corrida que falló después del último verde.
type CorridaRoja struct {
	jigd.Run
	// Sabidas: jig deja ver sus pruebas (una corrida por punta: la primera que falló en ella).
	Sabidas bool
	Fallos  []jigd.TestFailure
}

// Racha son las corridas rojas desde el último verde.
type Racha struct {
	Guardadas, Leidas int
	// Verde es la punta más alta que pasó entre las leídas; con HayVerde en false, ninguna de las leídas pasó.
	Verde    uint64
	HayVerde bool
	// UltimaCorrida es la corrida más nueva, roja o no.
	UltimaCorrida uint64
	Rojas         []CorridaRoja // de la más vieja a la más nueva
}

// LeerRacha lee las corridas y pide a jig las pruebas de las rojas desde el último verde.
func LeerRacha(ctx context.Context, j Jig, project string) (Racha, error) {
	runs, err := j.Runs(ctx, project, MaxCorridas, 0)
	if err != nil {
		return Racha{}, err
	}
	r := Racha{Guardadas: runs.Kept, Leidas: len(runs.Runs)}
	for _, x := range runs.Runs {
		r.UltimaCorrida = max(r.UltimaCorrida, x.RunID)
		if x.OK {
			r.Verde, r.HayVerde = max(r.Verde, x.Tip), true
		}
	}
	for _, x := range runs.Runs {
		if !x.OK && (!r.HayVerde || x.Tip > r.Verde) {
			r.Rojas = append(r.Rojas, CorridaRoja{Run: x})
		}
	}
	slices.SortFunc(r.Rojas, func(a, b CorridaRoja) int { return cmp.Compare(a.RunID, b.RunID) })
	var tips []uint64
	for _, x := range r.Rojas {
		if x.Tip > 0 && !slices.Contains(tips, x.Tip) {
			tips = append(tips, x.Tip)
		}
	}
	if len(tips) > MaxPuntas { // las primeras dicen desde cuándo; las últimas, si sigue
		tips = append(tips[:MaxPuntas/2:MaxPuntas/2], tips[len(tips)-MaxPuntas/2:]...)
	}
	for _, tip := range tips {
		cov, err := j.Tests(ctx, project, tip)
		if err != nil {
			return Racha{}, err
		}
		// Con verde o revertido, `failures` no es el de una corrida de la racha.
		if cov.Position != "after_green" || cov.FailedIn == nil {
			continue
		}
		for i := range r.Rojas {
			if r.Rojas[i].RunID == cov.FailedIn.RunID {
				r.Rojas[i].Sabidas, r.Rojas[i].Fallos = true, cov.Failures
			}
		}
	}
	return r, nil
}

// Vista es una corrida de la racha que vio fallar la prueba. El fallo entró entre Desde y Tip.
type Vista struct {
	Corrida, Desde, Tip uint64
	Cuando              time.Time
}

// Reintento es una ronda en la que falló y pasó al repetir.
type Reintento struct {
	Tip uint64
	At  time.Time
}

// Incidente es uno de los que la nombran.
type Incidente struct {
	jigd.IncidentHistory
	Sigue bool
}

// Historia es lo que jig deja saber de una prueba.
type Historia struct {
	Prueba string
	Activa bool
	Tip    uint64
	Estado string
	// Nombres son las etiquetas de jig que casan con la pedida: más de una si se pidió sin paquete.
	Nombres []string
	// Cuenta es nil si jig no la da (entrega pocas y olvida las que ni fallan seguidas ni pasaron al reintentar).
	Cuenta           *jigd.TestHistory
	Paquete, Archivo string
	Linea            int
	// Ultima es la última vez que jig la vio fallar, según lo que entrega.
	Ultima time.Time
	// Desde es el primer @N desde el que puede venir el fallo; 0 si no está fallando ni en la racha.
	Desde uint64
	// Primera y Reciente son la primera y la última corrida de la racha que la vieron fallar.
	Primera, Reciente *Vista
	// Vieron son las corridas de la racha que la nombran; Reintentadas, las de esas en que pasó al repetir.
	Vieron, Reintentadas int
	// Rojas son las corridas de la racha; Sabidas, de cuántas deja ver jig las pruebas.
	Rojas, Sabidas int
	Racha          Racha
	Reintentos     []Reintento
	Reversiones    []jigd.Revert // las que la nombran, la más nueva primero
	Incidentes     []Incidente   // el abierto primero
	Retenidas      []jigd.Held
}

// Armar junta la historia de la prueba pedida.
func Armar(pedida string, v jigd.VerifyFull, r Racha) Historia {
	h := Historia{Prueba: pedida, Activa: v.Enabled, Tip: v.Tip, Racha: r, Rojas: len(r.Rojas), Nombres: []string{}}
	nombrar := func(etiquetas ...string) bool {
		found := false
		for _, e := range etiquetas {
			if Nombra(e, pedida) {
				found = true
				if !slices.Contains(h.Nombres, e) {
					h.Nombres = append(h.Nombres, e)
				}
			}
		}
		return found
	}
	seen := func(t time.Time) {
		if t.After(h.Ultima) {
			h.Ultima = t
		}
	}
	at := func(ms int64) time.Time {
		if ms <= 0 {
			return time.Time{}
		}
		return time.UnixMilli(ms).UTC()
	}

	// La cuenta de la etiqueta exacta o, sin ella, la única que casa sin el paquete.
	var sueltas []jigd.TestHistory
	for _, t := range v.TestHistory {
		if !nombrar(t.Test) {
			continue
		}
		if t.Test == pedida {
			h.Cuenta = &t
		}
		sueltas = append(sueltas, t)
	}
	if h.Cuenta == nil && len(sueltas) == 1 {
		h.Cuenta = &sueltas[0]
	}
	if h.Cuenta != nil {
		seen(at(h.Cuenta.LastMs))
	}

	for _, run := range r.Rojas {
		if !run.Sabidas {
			continue
		}
		h.Sabidas++
		found, retried := false, true
		for _, f := range run.Fallos {
			if !nombrar(Etiqueta(f)) {
				continue
			}
			found, retried = true, retried && f.Flaky
			h.Paquete, h.Archivo, h.Linea = f.Package, f.File, f.Line
		}
		if !found {
			continue
		}
		h.Vieron++
		seen(at(run.FinishedMs))
		if retried {
			h.Reintentadas++
			continue
		}
		vista := &Vista{Corrida: run.RunID, Desde: run.Covers.From, Tip: run.Tip, Cuando: at(run.FinishedMs)}
		if h.Primera == nil {
			h.Primera = vista
		}
		h.Reciente = vista
	}

	var notas []struct {
		Tip    uint64   `json:"tip"`
		Tests  []string `json:"tests"`
		TimeMs int64    `json:"time_ms"`
	}
	if len(v.Flaky) > 0 && json.Unmarshal(v.Flaky, &notas) != nil {
		notas = nil
	}
	for _, n := range notas {
		if nombrar(n.Tests...) {
			h.Reintentos = append(h.Reintentos, Reintento{Tip: n.Tip, At: at(n.TimeMs)})
			seen(at(n.TimeMs))
		}
	}
	slices.SortStableFunc(h.Reintentos, func(a, b Reintento) int { return b.At.Compare(a.At) })

	for _, rv := range v.Reverts {
		if nombrar(rv.Tests...) {
			h.Reversiones = append(h.Reversiones, rv)
			seen(at(rv.TimeMs))
		}
	}
	slices.SortStableFunc(h.Reversiones, func(a, b jigd.Revert) int { return cmp.Compare(b.TimeMs, a.TimeMs) })

	abierto := false
	if in := v.Incident; in != nil && nombrar(in.Tests...) {
		abierto = true
		h.Incidentes = append(h.Incidentes, Incidente{IncidentHistory: jigd.IncidentHistory{Incident: *in}, Sigue: true})
		seen(at(in.OpenedMs))
		h.Desde = in.Green + 1
		if len(in.Suspects) > 0 {
			h.Desde = slices.Min(in.Suspects)
		}
	}
	for _, in := range v.History {
		if v.Incident != nil && in.ID == v.Incident.ID {
			continue
		}
		if nombrar(in.Tests...) {
			h.Incidentes = append(h.Incidentes, Incidente{IncidentHistory: in})
			seen(at(in.OpenedMs))
		}
	}

	retenida := false
	for _, held := range v.Held {
		if nombrar(held.Tests...) {
			h.Retenidas = append(h.Retenidas, held)
			retenida = retenida || held.StillRed
			seen(at(held.TimeMs))
		}
	}

	if h.Desde == 0 && h.Primera != nil {
		h.Desde = h.Primera.Desde
	}
	switch {
	case abierto || retenida || h.Reciente != nil && h.Reciente.Corrida == r.UltimaCorrida:
		h.Estado = Falla
	case h.Reciente != nil:
		h.Estado = EnRacha
	case len(h.Nombres) > 0:
		h.Estado = SinRojo
	default:
		h.Estado = NoConsta
	}
	slices.Sort(h.Nombres)
	return h
}

// Limites dice lo que jig no deja saber de esta prueba. Va en todas las salidas: sin ello, una lista vacía parece «nunca».
func (h Historia) Limites() []string {
	var out []string
	if !h.Activa {
		out = append(out, "La verificación está apagada: esto es lo que quedó de cuando estaba encendida.") // idioma: no (la API, para programas)
	}
	if h.Cuenta == nil {
		out = append(out, fmt.Sprintf("jig no da las cuentas de esta prueba: entrega las de %d como mucho, en orden alfabético, y solo de las que fallan seguidas o han pasado al reintentar.", JigDa)) // idioma: no (la API, para programas)
	}
	if h.Rojas > h.Sabidas {
		out = append(out, fmt.Sprintf("De %d corridas rojas desde el último verde, jig deja ver las pruebas de %d.", h.Rojas, h.Sabidas)) // idioma: no (la API, para programas)
	}
	if h.Racha.Leidas < h.Racha.Guardadas && !h.Racha.HayVerde {
		out = append(out, fmt.Sprintf("Se leyeron las %d corridas más nuevas de %d y ninguna pasó: la racha puede empezar antes.", h.Racha.Leidas, h.Racha.Guardadas)) // idioma: no (la API, para programas)
	}
	return append(out,
		"De las corridas anteriores al último verde jig no dice qué pruebas fallaron: las corridas guardadas solo traen totales.", // idioma: no (la API, para programas)
		fmt.Sprintf("De reversiones, incidentes cerrados y reintentos jig entrega los últimos %d.", JigDa))                        // idioma: no (la API, para programas)
}

// Reparaciones son los avisos de reparación abiertos de jig que nombran la prueba: quién la tiene tomada para arreglarla.
func Reparaciones(avisos []jigd.RepairNotice, pedida string) []jigd.RepairNotice {
	var out []jigd.RepairNotice
	for _, a := range avisos {
		if nombraAlguna(a.Tests, pedida) {
			out = append(out, a)
		}
	}
	return out
}
