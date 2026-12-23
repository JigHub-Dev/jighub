package tope

// Cuánto lleva una cuenta de cada tope («jh topes»). Quien arma una línea lee el mismo contador que decide el 429 o el 409: aquí
// solo se ordena lo que ese contador dio. Ningún tope se cambia ni se gasta por preguntar.

import (
	"slices"
	"time"
)

// Consumo es un tope con lo que va gastado de él.
type Consumo struct {
	Key   string
	Label string
	// Limit 0: sin tope.
	Limit, Used int64
	// Unit es «bytes» o vacío (cosas que se cuentan).
	Unit string
	// Window es cada cuánto cuenta un tope por tiempo; 0: no se libera solo.
	Window time.Duration
	// FreesAt es cuándo vuelve a haber sitio (si está lleno) o cuándo se libera lo primero gastado; cero: nada que esperar.
	FreesAt time.Time
	// Frees dice cómo se libera lo que no se libera solo.
	Frees string
}

// Remaining es lo que queda; 0 si no queda o si no hay tope.
func (c Consumo) Remaining() int64 {
	if c.Limit <= 0 {
		return 0
	}
	return max(c.Limit-c.Used, 0)
}

// Full dice si ya no cabe otro.
func (c Consumo) Full() bool { return c.Limit > 0 && c.Used >= c.Limit }

// Counted es un tope que no se libera solo.
func Counted(key, label string, limit, used int64, frees string) Consumo {
	return Consumo{Key: key, Label: label, Limit: max(limit, 0), Used: used, Frees: frees}
}

// Windowed es un tope de como mucho limit en cada window. times es cuándo se gastó cada uno; los de fuera de la ventana no cuentan.
func Windowed(key, label string, limit int, times []time.Time, window time.Duration, now time.Time) Consumo {
	in := make([]time.Time, 0, len(times))
	for _, t := range times {
		if now.Sub(t) < window {
			in = append(in, t)
		}
	}
	slices.SortFunc(in, time.Time.Compare)
	c := Consumo{Key: key, Label: label, Limit: int64(max(limit, 0)), Used: int64(len(in)), Window: window}
	switch {
	case limit > 0 && len(in) >= limit: // vuelve a caber cuando salgan de la ventana los que sobran
		c.FreesAt = in[len(in)-limit].Add(window)
	case len(in) > 0:
		c.FreesAt = in[0].Add(window)
	}
	return c
}
