package estadisticas

// Los incidentes repartidos por periodo: cuántos hubo, el tiempo en rojo y lo que se tardó en recuperar el verde. La
// pantalla «Estadísticas» da el total del rango; aquí va el mismo cálculo por día, semana o mes.

import (
	"time"

	"jighub/internal/jigd"
)

const (
	AgrupaDia    = "day"
	AgrupaSemana = "week"
	AgrupaMes    = "month"

	// DiasDeIncidentes es el rango sin pedir otro; MaxDiasDeIncidentes, el mayor.
	DiasDeIncidentes    = 90
	MaxDiasDeIncidentes = 365
)

// Caso es lo que de un incidente cuenta para las cifras.
type Caso struct {
	Abierto time.Time
	// Cerrado es cero si sigue abierto o si jig no guardó la hora.
	Cerrado                      time.Time
	Sigue, Descartado, Revertido bool
}

// CasosDe son los incidentes que jig guarda: el abierto y su historia.
func CasosDe(v jigd.VerifyFull) []Caso {
	reverted := map[int64]bool{}
	for _, rv := range v.Reverts {
		if rv.IncidentID != nil {
			reverted[*rv.IncidentID] = true
		}
	}
	var out []Caso
	open := v.Incident
	if open != nil {
		out = append(out, Caso{Abierto: time.UnixMilli(open.OpenedMs).UTC(), Sigue: true, Revertido: reverted[open.ID]})
	}
	for _, h := range v.History {
		if open != nil && h.ID == open.ID {
			continue
		}
		c := Caso{Abierto: time.UnixMilli(h.OpenedMs).UTC(), Descartado: h.Dismissed != nil, Revertido: reverted[h.ID] || h.RevertTx != nil}
		if h.ClosedMs > 0 && h.ClosedMs >= h.OpenedMs {
			c.Cerrado = time.UnixMilli(h.ClosedMs).UTC()
		}
		out = append(out, c)
	}
	return out
}

// Periodo son las cifras de un tramo de tiempo. La recuperación cuenta los cerrados dentro del tramo, sin los descartados.
type Periodo struct {
	Desde, Hasta                       time.Time
	Abiertos, Recuperados, Descartados int
	Roto, Media, Maximo                time.Duration
}

// Metricas son las cifras de un rango y de cada uno de sus periodos, del más antiguo al más reciente.
type Metricas struct {
	Total    Periodo
	Periodos []Periodo
	// AbiertosAhora y Revertidos (entre los abiertos en el rango).
	AbiertosAhora, Revertidos int
	// SinCierre: cerrados sin hora de cierre; no cuentan en el tiempo en rojo ni en la recuperación.
	SinCierre int
	// Ocultos son los que jig cuenta y ya no guarda. Con alguno, lo anterior a CompletoDesde puede estar incompleto.
	Ocultos       int
	CompletoDesde time.Time
}

func siguiente(t time.Time, agrupa string) time.Time {
	d := Dia00(t)
	switch agrupa {
	case AgrupaDia:
		return d.AddDate(0, 0, 1)
	case AgrupaMes:
		return time.Date(d.Year(), d.Month()+1, 1, 0, 0, 0, 0, time.UTC)
	}
	return d.AddDate(0, 0, 7-(int(d.Weekday())+6)%7) // las semanas empiezan en lunes
}

// MetricasDeIncidentes reparte los incidentes de los últimos `dias` días (hoy incluido) en periodos de `agrupa`.
func MetricasDeIncidentes(v jigd.VerifyFull, now time.Time, dias int, agrupa string) Metricas {
	now = now.UTC()
	casos := CasosDe(v)
	var m Metricas
	var ivs []Intervalo
	for _, c := range casos {
		if c.Sigue {
			m.AbiertosAhora++
		}
		if m.CompletoDesde.IsZero() || c.Abierto.Before(m.CompletoDesde) {
			m.CompletoDesde = c.Abierto
		}
		if c.Sigue || !c.Cerrado.IsZero() {
			ivs = append(ivs, Intervalo{Inicio: c.Abierto, Fin: c.Cerrado, Cerrado: !c.Cerrado.IsZero()})
		}
	}
	if n := v.Stats.Incidents - len(casos); n > 0 {
		m.Ocultos = n
	} else {
		m.CompletoDesde = time.Time{}
	}
	desde := Desde(now, dias)
	for _, c := range casos {
		if !c.Abierto.Before(desde) {
			if c.Revertido {
				m.Revertidos++
			}
		}
		if !c.Sigue && c.Cerrado.IsZero() && !c.Abierto.Before(desde) {
			m.SinCierre++
		}
	}
	tramo := func(a, b time.Time) Periodo {
		p := Periodo{Desde: a, Hasta: b}
		if b.After(now) {
			p.Hasta = now
		}
		p.Roto = TiempoRoto(a, p.Hasta, ivs)
		var suma time.Duration
		for _, c := range casos {
			if !c.Abierto.Before(a) && c.Abierto.Before(b) {
				p.Abiertos++
			}
			if c.Cerrado.IsZero() || c.Cerrado.Before(a) || !c.Cerrado.Before(b) {
				continue
			}
			if c.Descartado {
				p.Descartados++
				continue
			}
			d := c.Cerrado.Sub(c.Abierto)
			p.Recuperados++
			suma += d
			p.Maximo = max(p.Maximo, d)
		}
		if p.Recuperados > 0 {
			p.Media = suma / time.Duration(p.Recuperados)
		}
		return p
	}
	for a := desde; !a.After(now); a = siguiente(a, agrupa) {
		m.Periodos = append(m.Periodos, tramo(a, siguiente(a, agrupa)))
	}
	m.Total = tramo(desde, Dia00(now).AddDate(0, 0, 1))
	return m
}

// IntervalosDeVerify junta los incidentes cerrados de jig y el abierto en tramos con el tronco roto.
func IntervalosDeVerify(v jigd.VerifyFull) []Intervalo {
	var out []Intervalo
	for _, h := range v.History {
		iv := Intervalo{Inicio: time.UnixMilli(h.OpenedMs)}
		if h.ClosedMs > 0 {
			iv.Fin, iv.Cerrado = time.UnixMilli(h.ClosedMs), true
		} else {
			continue // sin cierre y fuera del abierto: jig no dice hasta cuándo duró
		}
		out = append(out, iv)
	}
	if in := v.Incident; in != nil {
		out = append(out, Intervalo{Inicio: time.UnixMilli(in.OpenedMs)})
	}
	return out
}
