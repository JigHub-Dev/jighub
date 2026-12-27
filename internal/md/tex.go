package md

import (
	_ "embed"
	"errors"
	"sync"
	"time"

	"github.com/dop251/goja"

	"jighub/internal/tope"
)

// TeX a MathML en el servidor. El navegador pinta el MathML solo: ni script ni cambios en la CSP.
//
// El convertidor es Temml (MIT), pensado para MathML Core, ejecutado con goja (MIT, JavaScript en Go puro, sin E/S). Se
// ejecuta con `trust: false` (sin \href, \includegraphics, \class ni \style) y con topes de tamaño, de expansiones de macros y
// de tiempo; lo que devuelve pasa además por cleanMathML, que es la barrera de verdad: nada de lo que escriba una persona
// llega a la página sin estar en esa lista de permitidos.
//
// temml/temml.min.js es la copia del paquete npm `temml`; la genera web/build.mjs (scripts/generar.sh) y no entra al tronco.

//go:embed temml/temml.min.js
var temmlJS string

const (
	maxTex     = 4000                   // bytes de una fórmula
	texTimeout = 500 * time.Millisecond // una fórmula que tarda más se muestra como texto
)

const temmlGlue = `;function jighubTex(t,d){return temml.renderToString(t,{displayMode:d,annotate:true,throwOnError:true,strict:false,trust:false,maxExpand:200,maxSize:[25,25]})}`

var temmlProgram = sync.OnceValues(func() (*goja.Program, error) {
	return goja.Compile("temml.min.js", temmlJS+temmlGlue, false)
})

type texVM struct {
	rt *goja.Runtime
	fn goja.Callable
}

// texSlots limita cuántas fórmulas se convierten a la vez y guarda los intérpretes ya cargados (un goja.Runtime no admite
// uso concurrente). Un hueco vacío (nil) se llena cuando se usa.
var texSlots = func() chan *texVM {
	c := make(chan *texVM, 2)
	c <- nil
	c <- nil
	return c
}()

func newTexVM() (*texVM, error) {
	prg, err := temmlProgram()
	if err != nil {
		return nil, err
	}
	rt := goja.New()
	rt.SetMaxCallStackSize(5000)
	if _, err := rt.RunProgram(prg); err != nil {
		return nil, err
	}
	fn, ok := goja.AssertFunction(rt.Get("jighubTex"))
	if !ok {
		return nil, errors.New("temml no cargó") // idioma: no: registro
	}
	return &texVM{rt: rt, fn: fn}, nil
}

// runTemml devuelve el MathML sin limpiar. transient dice que el fallo depende del momento (tiempo agotado) y no del texto.
func runTemml(tex string, display bool) (out string, transient bool) {
	slot := <-texSlots
	defer func() {
		if r := recover(); r != nil {
			slot, out, transient = nil, "", false
		}
		texSlots <- slot
	}()
	if slot == nil {
		vm, err := newTexVM()
		if err != nil {
			return "", true
		}
		slot = vm
	}
	timer := time.AfterFunc(texTimeout, func() { slot.rt.Interrupt("fórmula demasiado lenta") }) // idioma: no: registro
	v, err := slot.fn(goja.Undefined(), slot.rt.ToValue(tex), slot.rt.ToValue(display))
	if !timer.Stop() {
		// El aviso de interrupción puede estar llegando: ese intérprete no se vuelve a usar.
		slot = nil
		if err != nil {
			return "", true
		}
		return v.String(), false
	}
	if err != nil {
		var ex *goja.Exception
		if !errors.As(err, &ex) {
			slot = nil // desbordamiento de pila u otro fallo del intérprete
		}
		return "", false
	}
	return v.String(), false
}

var texCache = struct {
	sync.Mutex
	m    map[string]string
	size int
}{m: map[string]string{}}

// texToMathML convierte una fórmula en un <math> limpio. "" si no se puede: TeX mal escrito, una orden que no se admite,
// demasiado grande o demasiado lenta. Quien llama muestra entonces el texto original. late dice que fue por tiempo: eso no se
// guarda, porque otra vez puede salir.
func texToMathML(tex string, display bool) (out string, late bool) {
	if tex == "" || len(tex) > maxTex {
		return "", false
	}
	key := "i" + tex
	if display {
		key = "d" + tex
	}
	texCache.Lock()
	out, ok := texCache.m[key]
	texCache.Unlock()
	if ok {
		return out, false
	}
	raw, transient := runTemml(tex, display)
	if transient {
		return "", true
	}
	out = cleanMathML(raw, tex)
	texCache.Lock()
	defer texCache.Unlock()
	if texCache.size > int(tope.OwnCaches.Math) {
		texCache.m, texCache.size = map[string]string{}, 0
	}
	texCache.m[key] = out
	texCache.size += len(key) + len(out)
	return out, false
}
