package tope

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
)

// Nadie retiene memoria de tope.Heavy (ni el turno del trabajo grande) mientras un cliente envía despacio: primero se recibe el
// cuerpo entero, con ritmo y plazo, y después se aparta lo que cueste. Lo pequeño espera en memoria; lo grande, en disco (en la
// carpeta de SetSpool, que tiene que estar en disco de verdad). Lo que hay en recepción también tiene tope: en total y por cuenta
// (por dirección sin cuenta), y sin sitio se contesta antes de leer.

const (
	bodyInMemory  = 256 << 10
	bodyGrace     = 10 * time.Second // antes de exigir ritmo
	bodyStall     = 20 * time.Second // lo más que se espera sin recibir nada
	bodyMinRate   = 64 << 10         // bytes por segundo
	bodyTotalTime = 3 * time.Minute

	// Ninguna cuenta, con todos sus agentes, pasa de una cuarta parte de ningún total; los visitantes sin cuenta, por dirección y
	// entre todos, de una octava.
	bigPerAccount    = 2  // recepciones grandes a la vez por cuenta
	bigBodies        = 16 // y en todo el servidor
	bigAnonymous     = bigBodies / 8
	smallPerAccount  = 16       // en memoria a la vez por cuenta; las de hasta smallBody, por cada agente suyo
	smallBody        = 64 << 10 // un mensaje corriente: quien tiene muchos agentes hablando no se estorba
	smallFloor       = 16 << 10 // lo menos que cuenta recibir algo en memoria: la conexión también ocupa
	memoryBodies     = 32 << 20
	memoryPerAccount = memoryBodies / 4
	memoryAnonymous  = memoryBodies / 8
	diskBodies       = 512 << 20
	diskPerAccount   = 64 << 20 // hasta que se suelta el cuerpo, no solo mientras llega
	diskAnonymous    = diskBodies / 8
	unknownBody      = 32 << 20 // lo que se cuenta, como grande, de un cuerpo que no dice cuánto mide hasta que llega
	spoolPattern     = "jighub-cuerpo-"
)

// ErrSlowBody es un cuerpo que no llegó a tiempo.
var ErrSlowBody = errors.New("el envío llega demasiado despacio") // idioma: no

var bodies = struct {
	sync.Mutex
	dir            string
	diskFull       func() bool
	memory, disk   int64
	big            int
	bigBy, smallBy map[uuid.UUID]int
	memoryBy       map[uuid.UUID]int64 // lo de una cuenta en memoria, sume los agentes que sume
	diskBy         map[uuid.UUID]int64 // lo de una cuenta en disco, hasta que se suelta
	anonBig        int                 // y lo de todos los visitantes sin cuenta juntos
	anonMemory     int64
	anonDisk       int64
}{bigBy: map[uuid.UUID]int{}, smallBy: map[uuid.UUID]int{}, memoryBy: map[uuid.UUID]int64{}, diskBy: map[uuid.UUID]int64{}}

// SetSpool fija dónde esperan los cuerpos grandes y el freno de disco, y borra lo que dejara un proceso que murió. Se llama al
// arrancar.
func SetSpool(dir string, diskFull func() bool) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	left, _ := filepath.Glob(filepath.Join(dir, spoolPattern+"*"))
	for _, f := range left {
		_ = os.Remove(f)
	}
	bodies.Lock()
	defer bodies.Unlock()
	bodies.dir, bodies.diskFull = dir, diskFull
	return nil
}

// slot es el sitio de un cuerpo en recepción.
type slot struct {
	key, account uuid.UUID // contra quién cuenta el turno y contra quién los bytes
	anon, big    bool
	memory, disk int64
	arrived      bool
	dir          string
}

// admit aparta sitio para recibir n bytes.
func admit(key, account uuid.UUID, anon bool, n int64) (*slot, error) {
	bodies.Lock()
	defer bodies.Unlock()
	s := &slot{key: key, account: account, anon: anon, big: n > bodyInMemory, memory: max(n, smallFloor), dir: bodies.dir}
	by, per := bodies.smallBy, smallPerAccount
	if s.big {
		s.memory, s.disk, by, per = bodyInMemory, n, bodies.bigBy, bigPerAccount
	}
	// La última cuarta parte de cada total es para quien no tiene nada dentro: varias cuentas a la vez no la llenan con lo suyo.
	crowded := bodies.memoryBy[account] > 0 && bodies.memory+s.memory > memoryBodies*3/4 ||
		s.big && bodies.diskBy[account] > 0 && (bodies.big >= bigBodies*3/4 || bodies.disk+s.disk > diskBodies*3/4)
	if crowded || by[key] >= per || bodies.memory+s.memory > memoryBodies || bodies.memoryBy[account]+s.memory > memoryPerAccount ||
		(anon && bodies.anonMemory+s.memory > memoryAnonymous) ||
		(s.big && (bodies.big >= bigBodies || bodies.disk+s.disk > diskBodies || bodies.diskBy[account]+s.disk > diskPerAccount ||
			(anon && (bodies.anonBig >= bigAnonymous || bodies.anonDisk+s.disk > diskAnonymous)) ||
			(bodies.diskFull != nil && bodies.diskFull()))) {
		return nil, &MemoryError{}
	}
	by[key]++
	if s.big {
		bodies.big++
		if anon {
			bodies.anonBig++
		}
	}
	s.charge(s.memory, s.disk)
	return s, nil
}

// charge suma (o resta) lo que este cuerpo ocupa; con bodies tomado.
func (s *slot) charge(memory, disk int64) {
	bodies.memory += memory
	bodies.disk += disk
	if bodies.memoryBy[s.account] += memory; bodies.memoryBy[s.account] <= 0 {
		delete(bodies.memoryBy, s.account)
	}
	if bodies.diskBy[s.account] += disk; bodies.diskBy[s.account] <= 0 {
		delete(bodies.diskBy, s.account)
	}
	if s.anon {
		bodies.anonMemory += memory
		bodies.anonDisk += disk
	}
}

// arrive dice que ya llegaron size bytes: deja libre el turno y devuelve lo que sobra. inMemory dice que no pasó a disco.
func (s *slot) arrive(size int64, inMemory bool) {
	bodies.Lock()
	defer bodies.Unlock()
	s.leave()
	memory, disk := max(size, smallFloor), int64(0)
	if !inMemory {
		memory, disk = 0, size // ya está en disco
	}
	s.charge(memory-s.memory, disk-s.disk)
	s.memory, s.disk = memory, disk
}

// leave suelta el turno de recepción; con bodies tomado.
func (s *slot) leave() {
	if s.arrived {
		return
	}
	s.arrived = true
	by := bodies.smallBy
	if s.big {
		by = bodies.bigBy
		bodies.big--
		if s.anon {
			bodies.anonBig--
		}
	}
	if by[s.key]--; by[s.key] <= 0 {
		delete(by, s.key)
	}
}

// done devuelve todo el sitio. Se llama una sola vez.
func (s *slot) done() {
	bodies.Lock()
	defer bodies.Unlock()
	s.leave()
	s.charge(-s.memory, -s.disk)
}

// bodyKey dice contra quién cuenta recibir un cuerpo que declara length: lo corriente, contra quien lo manda, agente o
// persona; lo demás, y lo que no dice cuánto mide, contra la cuenta que paga.
func bodyKey(ctx context.Context, length int64) uuid.UUID {
	if length >= 0 && length <= smallBody {
		if actor, ok := authz.ActorFrom(ctx); ok && actor.ID != uuid.Nil {
			return actor.ID
		}
	}
	who, _, _ := Who(ctx)
	return who
}

// Received es un cuerpo ya recibido entero. El que pasó a disco, al entregar su último byte borra el archivo y devuelve su
// sitio: no espera a que termine la respuesta. El que está en memoria sigue ahí en manos de quien lo leyó, así que cuenta
// hasta Close. Close se llama siempre.
type Received struct {
	Size      int64
	src       io.Reader
	left      int64
	file      *os.File
	release   func()
	closeOnce sync.Once
}

func (b *Received) Read(p []byte) (int, error) {
	if b.left <= 0 {
		return 0, io.EOF
	}
	n, err := b.src.Read(p)
	if b.left -= int64(n); b.left <= 0 && b.file != nil {
		_ = b.Close()
	}
	return n, err
}

func (b *Received) Close() (err error) {
	b.closeOnce.Do(func() {
		b.left = 0
		b.src = nil
		if b.file != nil {
			err = b.file.Close()
		}
		b.release()
	})
	return err
}

type graceKey struct{}

// WithBodyGraceForTest cambia, en lo que se reciba con ctx, la espera antes de exigir ritmo: las pruebas no aguardan la de verdad.
func WithBodyGraceForTest(ctx context.Context, d time.Duration) context.Context {
	return context.WithValue(ctx, graceKey{}, d)
}

// Receive lee body entero sin apartar memoria de Heavy. ctx dice de quién es (ver Who) y length lo que declara medir
// (Content-Length; -1 si no se sabe). El tope de tamaño lo pone quien llama (http.MaxBytesReader). Sin sitio para recibirlo
// devuelve *MemoryError sin leer nada; quien envía demasiado despacio recibe ErrSlowBody o el error de plazo de la conexión.
func Receive(ctx context.Context, w http.ResponseWriter, length int64, body io.Reader) (*Received, error) {
	declared := length
	if declared < 0 { // por trozos cuenta como grande desde el principio; al llegar se devuelve lo que sobre
		declared = unknownBody
	}
	rc := http.NewResponseController(w)
	grace := bodyGrace
	if d, ok := ctx.Value(graceKey{}).(time.Duration); ok {
		grace = d
	}
	refuse := func(err error) error {
		w.Header().Set("Connection", "close")                   // no se va a leer lo que manda
		_ = rc.SetReadDeadline(time.Now().Add(5 * time.Second)) // ni se le espera al cerrar
		return err
	}
	account, _, anon := Who(ctx)
	held, err := admit(bodyKey(ctx, length), account, anon, declared)
	if err != nil {
		return nil, refuse(err)
	}
	ok := false
	defer func() {
		if !ok { // también si algo entra en pánico
			held.done()
			return
		}
		_ = rc.SetReadDeadline(time.Time{}) // lo que sigue no tiene plazo de lectura; lo que falló lo conserva
	}()
	r := &pacedBody{r: body, start: time.Now(), grace: grace, deadline: rc.SetReadDeadline}
	received := func(src io.Reader, size int64, file *os.File) *Received {
		ok = true
		held.arrive(size, file == nil)
		return &Received{Size: size, src: src, left: size, file: file, release: held.done}
	}
	var head bytes.Buffer
	n, err := io.CopyN(&head, r, bodyInMemory+1)
	if errors.Is(err, io.EOF) {
		return received(&head, n, nil), nil
	}
	if err != nil {
		return nil, err
	}
	f, err := os.CreateTemp(held.dir, spoolPattern+"*") // dir vacío (pruebas): la temporal del sistema
	if err != nil {
		return nil, err
	}
	_ = os.Remove(f.Name()) // queda abierto y desaparece al cerrarlo, pase lo que pase
	rest, err := io.Copy(f, io.MultiReader(&head, r))
	if err == nil {
		_, err = f.Seek(0, io.SeekStart)
	}
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	return received(f, rest, f), nil
}

// pacedBody pone plazo a cada lectura y corta lo que no sostiene el ritmo mínimo.
type pacedBody struct {
	r        io.Reader
	start    time.Time
	grace    time.Duration
	n        int64
	deadline func(time.Time) error
}

func (p *pacedBody) Read(b []byte) (int, error) {
	now := time.Now()
	due := p.start.Add(min(p.grace+time.Duration(p.n/bodyMinRate)*time.Second, bodyTotalTime))
	if !now.Before(due) {
		return 0, ErrSlowBody
	}
	if stall := now.Add(bodyStall); stall.Before(due) {
		due = stall
	}
	_ = p.deadline(due)
	n, err := p.r.Read(b)
	p.n += int64(n)
	return n, err
}

// Used es lo apartado ahora por peticiones y tareas de fondo.
func (m *Memory) Used() int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.used + m.back
}
