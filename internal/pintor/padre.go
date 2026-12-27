package pintor

import (
	"container/list"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"sync"
	"time"

	"jighub/internal/tope"
)

const (
	perHead = 1               // de esas, las de una misma persona (o visitante): quien manda un texto lento no toma las demás
	wait    = 3 * time.Second // espera por un hueco: pasado eso, texto sin formato; la página no se queda parada
	wall    = 4 * time.Second // reloj de una pintada, con el arranque del hijo dentro
	maxIn   = 24 << 20        // lo que el hijo acepta
	maxOut  = 32 << 20        // lo que el padre acepta de vuelta

	transient = 30 * time.Second // lo que se recuerda una muerte que puede no ser culpa del texto
	cpuKept   = time.Hour        // y una por pasar del procesador, que depende también de la máquina
	anonCPU   = time.Second      // procesador de una pintada con fórmulas pedida sin sesión
	visitKept = time.Minute      // cuánto se recuerda que las fórmulas de un texto no le caben a una visita sin sesión

	anonPaint  = 10 * time.Second // lo que una visita sin sesión ocupa los pintores en cada anonWindow; lo ya pintado no cuenta
	anonWindow = time.Minute

	exitRuntime = 2 // con este sale Go sin pila o sin memoria
)

var cacheMB = int(tope.OwnCaches.Painted) // caché de resultados

// Reserved es lo que pueden llegar a ocupar los hijos pintando a la vez: cuenta dentro del límite de memoria del servicio.
func Reserved() int64 { return ReservedFor(tope.Limit()) }

// ReservedFor es Reserved bajo un límite dado (0: sin límite).
func ReservedFor(limit int64) int64 { return int64(tope.Painters(limit)) * tope.PainterMemory }

// withFormulas dice, por operación, si un texto puede llevar fórmulas: lo más caro que pinta un hijo.
var withFormulas = map[string]func(src []byte) bool{}

// Formulas declara que op pinta fórmulas en los textos en los que may dice que sí. Se llama desde un init.
func Formulas(op string, may func(src []byte) bool) { withFormulas[op] = may }

// Pool son los procesos que pintan y lo que ya pintaron.
type Pool struct {
	path  string
	args  []string
	gate  *tope.Pool   // reparto por persona de los huecos
	math  *tope.Pool   // y, entre los textos con fórmulas, todos menos uno
	slots chan *worker // nil: hueco sin proceso todavía
	wall  time.Duration
	cpu   time.Duration // procesador que puede gastar una pintada
	now   func() time.Time
	anons *tope.Allowance // rato de pintor de cada visitante sin sesión

	mu    sync.Mutex
	items map[[32]byte]*list.Element
	order *list.List
	size  int
}

type entry struct {
	key    [32]byte
	out    []byte
	err    string
	failed bool      // el propio texto no se pudo pintar
	until  time.Time // si no es cero, «ocupado» hasta entonces: murió por algo que puede no ser suyo
}

type worker struct {
	cmd *exec.Cmd
	in  io.WriteCloser
	out io.ReadCloser
}

// Start prepara el grupo; path y args son la orden del hijo («jighub pintar»). Los procesos arrancan ya, para que la primera
// pintada no espere.
func Start(path string, args ...string) *Pool { return StartFor(tope.Limit(), path, args...) }

// StartFor es Start bajo un límite de memoria dado (0: sin límite): de él salen cuántos pintores hay y, si es uno solo,
// que ningún texto lo ocupe más que aloneCPULimit.
func StartFor(limit int64, path string, args ...string) *Pool {
	n := tope.Painters(limit)
	cpu := cpuLimit
	if n == 1 {
		cpu = aloneCPULimit
	}
	return start(n, cpu, path, args...)
}

func start(n int, cpu time.Duration, path string, args ...string) *Pool {
	p := &Pool{path: path, args: args, gate: tope.New(n, perHead, wait), math: tope.AccountsFirst(n-1, perHead, wait), slots: make(chan *worker, n), wall: wall, cpu: cpu, now: time.Now, items: map[[32]byte]*list.Element{}, order: list.New()}
	p.anons = tope.NewAllowance(anonPaint, anonWindow, func() time.Time { return p.now() })
	for range n {
		w, err := p.spawn()
		if err != nil {
			slog.Error("pintor: no arranca", "error", err)
		}
		p.slots <- w
	}
	return p
}

// turn toma el turno para pintar. Los textos con fórmulas no pasan de ocupar todos los pintores menos uno (con uno solo,
// ese): piden además un hueco entre ellos. Ninguno espera con un turno en la mano, así que no se traban entre sí ni con el
// reparto por persona, y el pintor que sobra queda para quien no lleva fórmulas. En la cola de las fórmulas quien tiene
// cuenta pasa delante de las visitas sin sesión, que ocupan como mucho un turno por dirección.
func (p *Pool) turn(ctx context.Context, math bool) (release func(), ok bool) {
	if !math {
		return p.gate.Acquire(ctx)
	}
	ctx, cancel := context.WithTimeout(ctx, wait) // entre las dos esperas, lo mismo que cualquiera
	defer cancel()
	for {
		mine, ok := p.math.Acquire(ctx)
		if !ok {
			return nil, false
		}
		if painter, ok := p.gate.TryAcquire(ctx); ok {
			return func() { painter(); mine() }, true
		}
		mine()
		// Espera a que haya pintor para quien pide, sin quedárselo, y vuelve a pedir los dos.
		painter, ok := p.gate.Acquire(ctx)
		if !ok {
			return nil, false
		}
		painter()
	}
}

// Close mata los procesos.
func (p *Pool) Close() {
	for range cap(p.slots) {
		if w := <-p.slots; w != nil {
			w.kill()
		}
	}
}

func (p *Pool) spawn() (*worker, error) {
	cmd := exec.Command(p.path, p.args...)
	// Sin el entorno del servidor: ni secretos ni configuración.
	cmd.Env = []string{"GOMAXPROCS=2", EnvChild + "=1"}
	cmd.Dir = "/"
	cmd.Stderr = os.Stderr
	isolate(cmd)
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return &worker{cmd: cmd, in: in, out: out}, nil
}

// kill mata al hijo y dice si había muerto él solo por lo que estaba pintando y, de ser así, si fue por el procesador.
func (w *worker) kill() (own, cpu bool) {
	// Si ya salió con un código suyo, la señal no lo cambia.
	killGroup(w.cmd)
	_ = w.in.Close()
	_ = w.cmd.Wait()
	switch w.cmd.ProcessState.ExitCode() {
	case exitCPU:
		return true, true
	case exitMemory, exitRuntime:
		return true, false
	}
	return false, false
}

var errDead = errors.New("pintor: el proceso ya no estaba") // idioma: no: error interno

// roundtrip manda una petición y espera la respuesta, con el reloj corriendo.
func (w *worker) roundtrip(req request, limit time.Duration) (response, error) {
	var res response
	timer := time.AfterFunc(limit, func() { killGroup(w.cmd) })
	defer timer.Stop()
	if err := writeFrame(w.in, req); err != nil {
		return res, errDead // no llegó a recibirla: no es culpa del texto
	}
	err := readFrame(w.out, maxOut, &res)
	return res, err
}

func (p *Pool) call(ctx context.Context, req request) ([]byte, error) {
	out, err := p.once(ctx, req)
	if errors.Is(err, errCut) { // una visita sin sesión: el mismo texto sin dibujar las fórmulas
		req.NoMath, req.Cut = true, 0
		return p.once(ctx, req)
	}
	return out, err
}

// errCut dice que las fórmulas de este texto no le caben a la visita sin sesión que lo pide.
var errCut = errors.New("las fórmulas no caben en lo que le toca a una visita sin sesión") // idioma: no: error interno

// visitKey es la clave de «a una visita sin sesión no le caben estas fórmulas»: solo la miran las visitas.
func visitKey(req request) [32]byte {
	text := failureKey(req)
	return sha256.Sum256(append([]byte("visita\x00"), text[:]...))
}

func (p *Pool) once(ctx context.Context, req request) ([]byte, error) {
	if len(req.Src)+len(req.Opts) > maxIn-1024 {
		return nil, ErrNotPainted
	}
	h := sha256.New()
	if req.NoMath {
		h.Write([]byte{0}) // aparte: no pisa lo dibujado ni se sirve a quien tiene cuenta
	}
	h.Write([]byte(req.Op))
	h.Write([]byte{0})
	h.Write(req.Opts)
	h.Write([]byte{0})
	h.Write(req.Src)
	var key [32]byte
	h.Sum(key[:0])
	// Un fallo se recuerda por el texto, sin las opciones: en un README llevan el @N de la dirección, y el mismo texto hostil se
	// volvería a intentar en cada versión que se visitara.
	text := failureKey(req)
	seen := func() (*entry, bool) {
		if e, ok := p.cached(text); ok {
			return e, true
		}
		return p.cached(key)
	}
	if e, ok := seen(); ok {
		return e.result()
	}
	may := withFormulas[req.Op]
	math := !req.NoMath && may != nil && may(req.Src)
	if _, _, anon := tope.Who(ctx); math && anon && anonCPU < p.cpu {
		req.Cut = anonCPU
	}
	// Lo ya dibujado se ha servido arriba; sin ello, una visita no vuelve a gastar en lo que hace poco no le cupo.
	cut := func() bool {
		if req.Cut == 0 {
			return false
		}
		_, ok := p.cached(visitKey(req))
		return ok
	}
	if cut() {
		return nil, errCut
	}
	// Gastado lo suyo, como sin hueco: no se recuerda, y lo ya pintado se le sigue sirviendo arriba.
	if p.anons.Spent(ctx) {
		return nil, ErrBusy
	}
	release, ok := p.turn(ctx, math)
	if !ok {
		return nil, ErrBusy
	}
	defer release()
	w := <-p.slots // hay tantos como huecos
	defer func() { p.slots <- w }()
	if e, ok := seen(); ok { // falló o se pintó mientras esperaba el hueco
		return e.result()
	}
	if cut() {
		return nil, errCut
	}
	if p.anons.Spent(ctx) { // lo gastó otra petición suya mientras esta esperaba
		return nil, ErrBusy
	}
	start := time.Now()
	defer func() { p.anons.Charge(ctx, time.Since(start)) }() // antes de soltar el turno
	for attempt := 0; ; attempt++ {
		if w == nil {
			var err error
			if w, err = p.spawn(); err != nil {
				slog.Error("pintor: no arranca", "error", err)
				return nil, ErrBusy
			}
		}
		req.CPU = max(p.cpu, ownCPU[req.Op])
		res, err := w.roundtrip(req, p.wall)
		if err == nil {
			if res.Recycle {
				w.kill()
				w, _ = p.spawn()
			}
			if res.Unpaintable { // lo dice el propio texto: se recuerda como si hubiera matado al hijo
				e := &entry{key: text, failed: true}
				p.remember(e)
				return e.result()
			}
			e := &entry{key: key, out: res.Out, err: res.Err}
			if res.Keep > 0 {
				e.until = p.now().Add(res.Keep)
			}
			if !res.NoStore && res.Err == "" { // una negativa puede ser del momento (sin hueco de análisis): no se guarda
				p.remember(e)
			}
			return e.result()
		}
		own, cpu := w.kill()
		w = nil
		if errors.Is(err, errDead) && attempt == 0 {
			continue
		}
		slog.Warn("pintor: un texto no se pudo pintar", "operacion", req.Op, "bytes", len(req.Src), "error", err)
		if cpu && req.Cut > 0 { // gastó lo de una visita sin sesión: no dice nada del texto para los demás
			w, _ = p.spawn()
			p.remember(&entry{key: visitKey(req), until: p.now().Add(visitKept)})
			return nil, errCut
		}
		// Solo lo que mató el propio texto por memoria o por pila se recuerda para siempre. El procesador depende también de la
		// máquina (cpuKept); el reloj o el núcleo sin memoria, de la carga: un rato, para no repetirlo en bucle.
		e := &entry{key: text, failed: own}
		switch {
		case cpu:
			e.until = p.now().Add(cpuKept)
		case !own:
			e.until = p.now().Add(transient)
		}
		p.remember(e)
		w, _ = p.spawn()
		return e.result()
	}
}

// failureKey es la clave de «este texto no se pudo pintar con esta operación».
func failureKey(req request) [32]byte {
	h := sha256.New()
	h.Write([]byte("fallo\x00"))
	h.Write([]byte(req.Op))
	h.Write([]byte{0})
	h.Write(req.Src)
	var key [32]byte
	h.Sum(key[:0])
	return key
}

func (e *entry) result() ([]byte, error) {
	switch {
	case e.failed:
		return nil, ErrNotPainted
	case !e.until.IsZero() && e.out == nil:
		return nil, ErrBusy
	case e.err != "":
		return nil, errors.New(e.err)
	}
	return e.out, nil
}

func (e *entry) weight() int { return len(e.out) + len(e.err) + 128 }

func (p *Pool) cached(key [32]byte) (*entry, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	el, ok := p.items[key]
	if !ok {
		return nil, false
	}
	e := el.Value.(*entry)
	if !e.until.IsZero() && p.now().After(e.until) {
		p.order.Remove(el)
		delete(p.items, key)
		p.size -= e.weight()
		return nil, false
	}
	p.order.MoveToFront(el)
	return e, true
}

func (p *Pool) remember(e *entry) {
	if e.weight() > cacheMB/2 { // cabe lo más grande que sale de un README: lo que no se recuerda se repinta en cada visita
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if _, ok := p.items[e.key]; ok {
		return
	}
	p.items[e.key] = p.order.PushFront(e)
	p.size += e.weight()
	for p.size > cacheMB {
		old := p.order.Remove(p.order.Back()).(*entry)
		delete(p.items, old.key)
		p.size -= old.weight()
	}
}
