package histlineas

// Seguir las líneas de una versión de un archivo, igual para la web y para la API (con ella MCP y la terminal): las dos piden
// Results.Follow, así dan el mismo autor y la primera lectura de cada versión se paga una sola vez. Lo guardado no depende de
// quién pregunta (va sin tapar); los permisos los comprueba quien llama y las claves se tapan en cada petición.

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"hash/fnv"
	"maps"
	"strconv"
	"strings"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sync/singleflight"

	"jighub/internal/db"
	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/tapado"
	"jighub/internal/tope"
)

// ErrBusy: hay demasiados cálculos a la vez.
var ErrBusy = errors.New("demasiados cálculos de autoría a la vez") // idioma: no (interno: no se enseña)

// Followable dice si se sigue dentro de data: hasta MaxFile y sin un "\r" suelto, que la web parte en otra línea y el diff de jig
// no.
func Followable(data []byte) bool {
	return len(data) <= MaxFile && bytes.Count(data, []byte{'\r'}) == bytes.Count(data, []byte("\r\n"))
}

// Store es lo que Follow lee y guarda en la base (store.Querier).
type Store interface {
	DiffStore
	RecordStore
}

// scopeOf distingue lo guardado de un proyecto: el de jig (el nombre se puede volver a usar, y `jig push` sustituye el @1 de uno
// recién creado) y lo que quien mira puede leer (claves tapadas).
func scopeOf(ctx context.Context, jd *jigd.Client, p store.Project) string {
	scope := jigd.ProjectKey(p.ID, p.JigdProject, p.JigdCreatedMs)
	if jd.ReceiveOnly(ctx, p.JigdProject) {
		scope += "+push"
	}
	return scope + jd.Vista(ctx, p.JigdProject)
}

// Version es la autoría de una versión de un archivo, antes de seguir lo movido.
type Version struct {
	Path    string
	Tx      uint64
	Renamed []string // nombres anteriores del archivo
	LineTx  []uint64
	// Times son las horas de los tramos de jig, solo en un tronco que no es principal: su nombre se puede volver a usar, y
	// entonces su @N es otro cambio.
	Times []int64
}

// Content da el contenido de la versión y cómo soltar lo que haya apartado para seguirla (nil: nada). Solo se llama si hay que
// calcular.
type Content func(ctx context.Context) (data []byte, release func(), err error)

// keyOf es la llave en Results de v. No lleva nada de quien pregunta.
func keyOf(ctx context.Context, jd *jigd.Client, p store.Project, v Version) string {
	sum := fnv.New64a()
	buf := make([]byte, 0, 8*(len(v.LineTx)+len(v.Times)))
	for _, n := range v.LineTx {
		buf = binary.LittleEndian.AppendUint64(buf, n)
	}
	for _, n := range v.Times {
		buf = binary.LittleEndian.AppendUint64(buf, uint64(n))
	}
	_, _ = sum.Write(buf)
	return scopeOf(ctx, jd, p) + "|" + jigd.TrunkOf(ctx) + "|" + strconv.FormatUint(v.Tx, 10) + "|" + strconv.FormatUint(sum.Sum64(), 16) + "|" + v.Path
}

// Results guarda en memoria, hasta max bytes, lo seguido de cada versión: no cambia nunca. Sin sitio se olvida cualquiera.
type Results struct {
	mu         sync.Mutex
	m          map[string]kept
	bytes, max int
	flight     singleflight.Group
}

type kept struct {
	res   MoveResult
	size  int
	until time.Time // cero: sin plazo; lo cortado por el plazo dura poco
}

// NewResults hace una memoria de max bytes.
func NewResults(max int) *Results { return &Results{m: map[string]kept{}, max: max} }

// Follow es FollowMoves de la versión v de un archivo de p, con sus turnos, su memoria, los diffs guardados y las reversiones,
// una sola vez por versión para todos. known son las fichas de los cambios de v.LineTx que quien llama ya tenga leídas (nil
// vale). Los permisos los comprueba quien llama, en cada petición; el tronco lo pone ctx. Lo que da sale con las claves tapadas
// para quien no es miembro, y no se modifica.
func (c *Results) Follow(ctx context.Context, q Store, jd *jigd.Client, p store.Project, v Version, content Content, known map[int64]store.TrunkIndex) (MoveResult, error) {
	// Se calcula para todos: sin tapar, fuera del lote de db.Juntas (quien espera puede ser otra lectura de él) y sin que la
	// cancelación de quien llegó primero lo corte.
	shared := tapado.ComoSistema(db.Sola(context.WithoutCancel(ctx)))
	res, err := c.get(ctx, keyOf(shared, jd, p, v), func() (MoveResult, error) {
		cctx, cancel := context.WithTimeout(shared, 20*time.Second)
		defer cancel()
		return compute(cctx, q, jd, p, v, content, known)
	})
	if err != nil {
		return MoveResult{}, err
	}
	return forReader(ctx, jd, p.JigdProject, res), nil
}

func compute(ctx context.Context, q Store, jd *jigd.Client, p store.Project, v Version, content Content, known map[int64]store.TrunkIndex) (MoveResult, error) {
	data, release, err := content(ctx)
	if release != nil {
		defer release()
	}
	var large *jigd.ContentTooLarge
	if errors.As(err, &large) || (err == nil && (!Followable(data) || bytes.IndexByte(data, 0) >= 0)) {
		return MoveResult{LineTx: v.LineTx, From: make([]Origin, len(v.LineTx))}, nil
	}
	if err != nil {
		return MoveResult{}, err
	}
	done, ok := MoveGate.Acquire(ctx)
	if !ok {
		return MoveResult{}, ErrBusy
	}
	defer done()
	_, free, err := tope.Heavy.Reserve(ctx, MoveMemory)
	if err != nil {
		return MoveResult{}, err
	}
	defer free()
	in := MoveInput{Path: v.Path, Renamed: v.Renamed, LineTx: v.LineTx, Lines: strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")}
	in.Reverted = Reverted(q, jd, p, in.LineTx, known)
	return FollowMoves(ctx, Saved(ctx, q, jd, p), p.JigdProject, in)
}

// forReader es res para quien lee en ctx: tapados el motivo y la tarea si no es miembro. Lo guardado no se toca.
func forReader(ctx context.Context, jd *jigd.Client, project string, res MoveResult) MoveResult {
	var info map[uint64]jigd.BlameRange
	for tx, r := range res.Info {
		motive, task := tapado.Texto(r.Motive), tapado.Texto(r.Task)
		if motive == r.Motive && task == r.Task {
			continue
		}
		if info == nil {
			if jd.Vista(ctx, project) == "" {
				return res
			}
			info = maps.Clone(res.Info)
		}
		r.Motive, r.Task = motive, task
		info[tx] = r
	}
	if info != nil {
		res.Info = info
	}
	return res
}

func (c *Results) lookup(key string) (MoveResult, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	k, ok := c.m[key]
	if !ok || (!k.until.IsZero() && !time.Now().Before(k.until)) {
		return MoveResult{}, false
	}
	return k.res, true
}

// get da lo guardado en key o lo que calcule load, una sola vez a la vez por llave.
func (c *Results) get(ctx context.Context, key string, load func() (MoveResult, error)) (MoveResult, error) {
	for again := false; ; again = true {
		if res, ok := c.lookup(key); ok {
			return res, nil
		}
		led := false
		v, err, _ := c.flight.Do(key, func() (any, error) {
			led = true
			if res, ok := c.lookup(key); ok { // otro acabó entre tanto
				return res, nil
			}
			res, err := load()
			if err != nil {
				return nil, err
			}
			c.put(key, res)
			return res, nil
		})
		if err == nil {
			return v.(MoveResult), nil
		}
		// El fallo de quien calculaba (se canceló, no tenía memoria) no es de quien esperaba: hace el suyo, una vez.
		if led || again || ctx.Err() != nil {
			return MoveResult{}, err
		}
	}
}

func (c *Results) put(key string, res MoveResult) {
	k := kept{res: res, size: len(key) + res.weight()}
	if d := res.Lasts(); d > 0 {
		k.until = time.Now().Add(d)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.bytes -= c.m[key].size
	delete(c.m, key)
	if k.size > c.max/4 {
		return
	}
	for old, e := range c.m {
		if c.bytes+k.size <= c.max {
			break
		}
		c.bytes -= e.size
		delete(c.m, old)
	}
	c.m[key] = k
	c.bytes += k.size
}

// weight es, por lo alto, lo que ocupa en memoria.
func (r MoveResult) weight() int {
	n := 128 + 8*len(r.LineTx) + int(unsafe.Sizeof(Origin{}))*len(r.From)
	for _, o := range r.From {
		n += len(o.Path)
	}
	for _, i := range r.Info {
		n += 256 + len(i.Agent) + len(i.Task) + len(i.Motive)
		if i.Human != nil {
			n += len(*i.Human)
		}
		if i.Model != nil {
			n += len(*i.Model)
		}
	}
	return n
}
