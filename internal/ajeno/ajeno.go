// Package ajeno es la red de los analizadores de contenido que escribe cualquiera: un fallo al analizarlo se queda en
// «no se pudo analizar», con registro y sin volcar el contenido, y no tumba el proceso. recover no atrapa el desbordamiento
// de pila ni la falta de memoria, y el plazo no detiene al que ya corre: para eso cada analizador topa el tamaño y la hondura
// antes de analizar.
package ajeno

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"runtime"
	"runtime/debug"
	"sync"
	"time"

	"jighub/internal/idioma"
	"jighub/internal/obs"
	"jighub/internal/textos"
)

// ErrNoAnalizado es lo que queda de un análisis que falló, no acabó a tiempo o no cabe en su tope.
var ErrNoAnalizado = idioma.NuevoError(textos.ProyectoBaseAAjenoNoAnalizado)

// Plazo es lo que se espera a un análisis. Es holgado: los topes de cada analizador lo dejan muy por debajo.
const Plazo = 10 * time.Second

// Tope es el mayor contenido que se analiza. Cada analizador tiene además el suyo, menor.
const Tope = 32 << 20

// Fallos cuenta los análisis que no se pudieron hacer.
var Fallos = obs.NewCounterVec("jighub_analisis_fallidos_total", "Análisis de contenido ajeno que no se pudieron hacer, por analizador y motivo (panico, plazo, grande).", "analizador", "motivo") // idioma: no

func init() { obs.Default.Register(Fallos) }

// Red se pone con defer en la entrada de un analizador. Si entra en pánico lo anota y llama a falla (puede ser nil), que deja
// el resultado en «no se pudo analizar».
func Red(que string, falla func(error)) {
	v := recover()
	if v == nil {
		return
	}
	Fallos.Inc(que, "panico")
	slog.Error("no se pudo analizar", "analizador", que, "motivo", "panico", "clase", clase(v), "pila", string(debug.Stack()))
	if falla != nil {
		falla(fmt.Errorf("%s: %w", que, ErrNoAnalizado))
	}
}

// clase es lo que se puede escribir de un pánico: el valor puede llevar trozos del archivo. Los del propio Go solo traen
// índices y tipos.
func clase(v any) string {
	if e, ok := v.(runtime.Error); ok {
		return e.Error()
	}
	return fmt.Sprintf("%T", v)
}

// huecos limita los análisis a la vez de cada analizador, contando los que ya nadie espera: así uno que se atasca no
// acumula goroutines sin fin ni deja sin sitio a los demás.
var huecos sync.Map // analizador → chan struct{}

func huecosDe(que string) chan struct{} {
	if c, ok := huecos.Load(que); ok {
		return c.(chan struct{})
	}
	c, _ := huecos.LoadOrStore(que, make(chan struct{}, max(8, 4*runtime.GOMAXPROCS(0))))
	return c.(chan struct{})
}

// Analizar corre f, que analiza tam bytes, con su tope de tamaño, su plazo y la red. f corre en otra goroutine y puede seguir
// después de volver: solo puede leer lo que recibe y dar su resultado, sin escribir en lo de quien llama.
func Analizar[T any](ctx context.Context, que string, tam, tope int, plazo time.Duration, f func() (T, error)) (T, error) {
	var nada T
	if tam > tope {
		Fallos.Inc(que, "grande")
		slog.Warn("no se pudo analizar", "analizador", que, "motivo", "grande", "bytes", tam, "tope", tope)
		return nada, fmt.Errorf("%s: demasiado grande: %w", que, ErrNoAnalizado)
	}
	if err := ctx.Err(); err != nil {
		return nada, err
	}
	espera, cancel := context.WithTimeout(ctx, plazo)
	defer cancel()
	tarde := func() (T, error) {
		if err := ctx.Err(); errors.Is(err, context.Canceled) { // se fue quien lo pedía: no es un fallo del análisis
			return nada, err
		}
		Fallos.Inc(que, "plazo")
		slog.Warn("no se pudo analizar", "analizador", que, "motivo", "plazo", "bytes", tam)
		return nada, fmt.Errorf("%s: sin terminar a tiempo: %w", que, ErrNoAnalizado) // idioma: no
	}
	sitio := huecosDe(que)
	select {
	case sitio <- struct{}{}:
	case <-espera.Done():
		return tarde()
	}
	type salida struct {
		v   T
		err error
	}
	hecho := make(chan salida, 1)
	go func() {
		defer func() { <-sitio }()
		var s salida
		defer func() { hecho <- s }()
		defer Red(que, func(err error) { s = salida{err: err} })
		s.v, s.err = f()
	}()
	select {
	case s := <-hecho:
		return s.v, s.err
	case <-espera.Done():
		return tarde()
	}
}
