package pintor

import (
	"bufio"
	"cmp"
	"errors"
	"io"
	"os"
	"runtime/debug"
	"runtime/metrics"
	"sync/atomic"
	"time"

	"jighub/internal/tope"
)

// EnvChild marca el entorno de un proceso pintor.
const EnvChild = "JIGHUB_PINTOR"

const (
	cpuLimit      = 2 * time.Second // procesador de una pintada
	aloneCPULimit = time.Second     // con un solo pintor: nadie más pinta mientras tanto
	served        = 200             // pintadas antes de reciclar el proceso
	// memLimit es la memoria de una pintada, sobre la que ya usa el proceso al arrancar (lo demás de tope.PainterMemory).
	memLimit = tope.PainterMemory - 48<<20
)

var (
	painting  atomic.Int64 // cpuLimit de la pintada en curso; 0 fuera del pintor
	abandoned atomic.Bool
	mathOff   atomic.Bool // la pintada en curso no dibuja fórmulas
)

// CPULimit es el procesador que puede gastar la pintada en curso: quien tiene un tope propio dentro de ella lo ajusta a este.
func CPULimit() time.Duration {
	if d := painting.Load(); d > 0 {
		return time.Duration(d)
	}
	return cpuLimit
}

// MathOff dice si la pintada en curso deja las fórmulas sin dibujar.
func MathOff() bool { return mathOff.Load() }

// Abandoned avisa de que la pintada deja trabajo corriendo que no se puede interrumpir: tras contestar, el proceso se
// recicla y no le gasta procesador a la siguiente.
func Abandoned() { abandoned.Store(true) }

// Códigos de salida del vigilante (salen en el registro del padre como «exit status»).
const (
	exitCPU    = 70
	exitMemory = 71
)

func used() uint64 {
	s := []metrics.Sample{{Name: "/memory/classes/total:bytes"}, {Name: "/memory/classes/heap/released:bytes"}}
	metrics.Read(s)
	return s[0].Value.Uint64() - s[1].Value.Uint64()
}

// Serve es el proceso pintor: lee peticiones de r y contesta en w hasta que r se cierre. No abre la base, la red ni archivos.
func Serve(r io.Reader, w io.Writer) error {
	debug.SetMaxStack(64 << 20)
	debug.SetGCPercent(50)
	for _, warm := range warmups {
		warm()
	}
	base := used()
	debug.FreeOSMemory() // cargar deja más basura que lo que se queda; los topes siguen contando desde lo de antes
	debug.SetMemoryLimit(int64(base) + memLimit*3/4)
	limitProcess()
	g := newGuard(base)
	go g.watch()
	in, out := bufio.NewReader(r), bufio.NewWriter(w)
	for n := 1; ; n++ {
		var req request
		if err := readFrame(in, maxIn, &req); err != nil {
			if err == io.EOF {
				return nil
			}
			return err
		}
		painting.Store(int64(req.CPU))
		mathOff.Store(req.NoMath)
		g.begin(cmp.Or(req.Cut, req.CPU, cpuLimit))
		res := handle(req)
		g.end()
		res.Recycle = n >= served || used() > base+memLimit/2 || abandoned.Load()
		if err := writeFrame(out, res); err != nil {
			return err
		}
		if err := out.Flush(); err != nil {
			return err
		}
	}
}

func handle(req request) (res response) {
	h, ok := handlers[req.Op]
	if !ok {
		return response{Err: "operación desconocida: " + req.Op} // idioma: no: error interno
	}
	defer func() {
		if recover() != nil {
			res = response{Err: "el pintor falló"} // idioma: no: error interno
		}
	}()
	out, err := h(req.Opts, req.Src)
	if errors.Is(err, ErrNotPainted) {
		return response{Unpaintable: true}
	}
	if err != nil {
		return response{Err: err.Error()}
	}
	return out
}

const (
	restAfter = 30 * time.Second // sin pintar, para devolver la memoria
	restOver  = 16 << 20         // y solo si hay de más al menos esto
)

// guard vigila la pintada en curso. Sin ninguna no despierta, salvo una vez, restAfter después de la última, para devolver al
// sistema lo que dejó: un pintor quieto no gasta procesador.
type guard struct {
	base  uint64
	busy  atomic.Int64  // procesador gastado al empezar la pintada en curso, más uno; 0 si no hay ninguna
	limit atomic.Int64  // y cuánto puede gastar
	wake  chan struct{} // empezó una pintada
	looks atomic.Int64  // veces que ha mirado

	rested uint64 // lo que ocupaba la última vez que devolvió la memoria
}

func newGuard(base uint64) *guard {
	return &guard{base: base, wake: make(chan struct{}, 1), rested: used()}
}

func (g *guard) begin(limit time.Duration) {
	g.limit.Store(int64(limit))
	g.busy.Store(int64(cpuTime()) + 1)
	select {
	case g.wake <- struct{}{}:
	default: // ya tiene un aviso sin recoger: al recogerlo verá esta
	}
}

func (g *guard) end() { g.busy.Store(0) }

// watch mata el proceso si la pintada en curso se pasa de memoria o de procesador: el analizador no se puede interrumpir.
func (g *guard) watch() {
	rest := time.NewTimer(restAfter)
	for {
		select {
		case <-g.wake:
		case <-rest.C:
			if g.busy.Load() == 0 && used() > g.rested+restOver {
				debug.FreeOSMemory()
				g.rested = used()
			}
			continue
		}
		tick := time.NewTicker(5 * time.Millisecond)
		for start := g.busy.Load(); start != 0; start = g.busy.Load() {
			<-tick.C
			g.looks.Add(1)
			if used() > g.base+memLimit {
				os.Exit(exitMemory)
			}
			if cpuTime()-time.Duration(start-1) > time.Duration(g.limit.Load()) && g.busy.Load() == start {
				os.Exit(exitCPU)
			}
		}
		tick.Stop()
		rest.Reset(restAfter)
	}
}
