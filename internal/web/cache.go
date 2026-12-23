package web

import (
	"context"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/sync/singleflight"

	"jighub/internal/pintor"
)

// cache es una memoria pequeña con vencimiento y una sola carga simultánea por clave. Lo inmutable (todo lo que cuelga de
// un @N ya entrado) se guarda con ttl largo; el estado vivo, con unos segundos.
type cache struct {
	mu  sync.Mutex
	m   map[string]cached
	max int
	// bytes es lo que pesa lo guardado (cache_peso.go) y limit, lo más que puede pesar.
	bytes, limit int
	sf           singleflight.Group
	tree         treeFlights // lecturas de carpeta por tramos en curso (code_navegacion.go)
	// epoch sube con cada drop: una carga que empezó antes no se guarda (traería un dato anterior al cambio) y las peticiones
	// posteriores no se unen a ella en el singleflight.
	epoch uint64
	// ahead adelanta el reloj de lo guardado: las pruebas lo usan para no esperar a que caduque. Cero en el servidor.
	ahead atomic.Int64
}

type cached struct {
	val  any
	exp  time.Time
	size int
}

// remove y store se llaman con c.mu tomado.
func (c *cache) remove(key string) {
	c.bytes -= c.m[key].size
	delete(c.m, key)
}

// store guarda val haciendo sitio; size es weigh(val), que se calcula fuera del candado.
func (c *cache) store(key string, val any, size int, ttl time.Duration) {
	c.remove(key)
	if size > c.limit/4 {
		return
	}
	full := func() bool { return len(c.m) >= c.max || c.bytes+size > c.limit }
	if full() {
		now := c.now()
		for k, e := range c.m {
			if now.After(e.exp) {
				c.remove(k)
			}
		}
		for k := range c.m {
			if !full() {
				break
			}
			c.remove(k)
		}
	}
	c.m[key] = cached{val: val, exp: c.now().Add(ttl), size: size}
	c.bytes += size
}

// now es la hora con la que se guarda y caduca.
func (c *cache) now() time.Time { return time.Now().Add(time.Duration(c.ahead.Load())) }

func sizeOf(key string, val any) int { return len(key) + weigh(reflect.ValueOf(val), 0) }

func newCache(max int) *cache { return &cache{m: map[string]cached{}, max: max, limit: maxCacheBytes} }

// drop olvida lo guardado cuyas claves empiezan por alguno de los prefijos.
func (c *cache) drop(prefixes ...string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.epoch++
	for k := range c.m {
		for _, p := range prefixes {
			if strings.HasPrefix(k, p) {
				c.remove(k)
				break
			}
		}
	}
}

// forever es el ttl de lo inmutable.
const forever = 24 * time.Hour

// peek da lo guardado en key si sigue vigente, sin cargar nada.
func peek[T any](c *cache, key string) (T, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e, ok := c.m[key]; ok && c.now().Before(e.exp) {
		return e.val.(T), true
	}
	var zero T
	return zero, false
}

func memo[T any](c *cache, key string, ttl time.Duration, load func() (T, error)) (T, error) {
	return remember(c, key, ttl, false, nil, load)
}

// memoPainted es memo para lo inmutable que pinta el pintor: si a quien cargaba le salió a medias porque gastó su rato de
// pintor, es solo suyo, y quien esperaba la misma carga hace la suya.
func memoPainted[T any](ctx context.Context, c *cache, key string, load func() (T, error)) (T, error) {
	return remember(c, key, forever, false, func() bool { return pintor.Spent(ctx) }, load)
}

// ownOnly marca, para quienes esperaban la misma carga, algo que solo vale para quien la hizo.
type ownOnly struct{ val any }

// memoFixed es memo para lo que no cambia nunca (algo entre dos @N fijos): un drop de otra cosa mientras se calcula no lo
// descarta, y las visitas que llegan entre tanto esperan a esa carga en vez de empezar otra.
func memoFixed[T any](c *cache, key string, load func() (T, error)) (T, error) {
	return remember(c, key, forever, true, nil, load)
}

// own, si está, dice tras una carga a medias si lo que le faltó es cosa de quien cargaba.
func remember[T any](c *cache, key string, ttl time.Duration, fixed bool, own func() bool, load func() (T, error)) (T, error) {
	c.mu.Lock()
	if e, ok := c.m[key]; ok && c.now().Before(e.exp) {
		c.mu.Unlock()
		return e.val.(T), nil
	}
	ep := c.epoch
	c.mu.Unlock()
	flight := key + "#"
	if !fixed {
		flight += strconv.FormatUint(ep, 10)
	}
	led := false // la carga es la de esta llamada
	v, err, _ := c.sf.Do(flight, func() (any, error) {
		led = true
		val, err := load()
		if err != nil {
			return nil, err
		}
		// Lo que salió a medias porque no había hueco no se guarda.
		if d, ok := any(val).(interface{ Degraded() bool }); ok && d.Degraded() {
			if own != nil && own() {
				return ownOnly{val}, nil
			}
			return val, nil
		}
		// Lo que salió a medias por tiempo se guarda menos, para volver a intentarlo.
		if d, ok := any(val).(interface{ Lasts() time.Duration }); ok {
			if lasts := d.Lasts(); lasts > 0 {
				ttl = min(ttl, lasts)
			}
		}
		size := sizeOf(key, val)
		c.mu.Lock()
		if fixed || ep == c.epoch {
			c.store(key, val, size, ttl)
		}
		c.mu.Unlock()
		return val, nil
	})
	if err != nil {
		var zero T
		return zero, err
	}
	if o, ok := v.(ownOnly); ok {
		if !led {
			return remember(c, key, ttl, fixed, own, load)
		}
		v = o.val
	}
	return v.(T), nil
}
