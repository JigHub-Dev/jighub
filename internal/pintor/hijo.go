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
	debug.SetMemoryLimit(int64(base) + memLimit*3/4)
	limitProcess()
	var busy atomic.Int64  // procesador gastado al empezar la pintada en curso, más uno; 0 si no hay ninguna
	var limit atomic.Int64 // y cuánto puede gastar
	go watch(&busy, &limit, base)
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
		limit.Store(int64(cmp.Or(req.Cut, req.CPU, cpuLimit)))
		busy.Store(int64(cpuTime()) + 1)
		res := handle(req)
		busy.Store(0)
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
		return response{Err: "operación desconocida: " + req.Op}
	}
	defer func() {
		if recover() != nil {
			res = response{Err: "el pintor falló"}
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

// watch mata el proceso si la pintada en curso se pasa de memoria o de procesador: el analizador no se puede interrumpir.
func watch(busy, limit *atomic.Int64, base uint64) {
	for range time.Tick(5 * time.Millisecond) {
		start := busy.Load()
		if start == 0 {
			continue
		}
		if used() > base+memLimit {
			os.Exit(exitMemory)
		}
		if cpuTime()-time.Duration(start-1) > time.Duration(limit.Load()) && busy.Load() == start {
			os.Exit(exitCPU)
		}
	}
}
