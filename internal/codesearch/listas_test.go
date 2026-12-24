package codesearch

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/jigd"
	"jighub/internal/tope"
)

// arbol es un proyecto de dirs carpetas con perDir archivos cada una, con rutas de pathLen bytes, generado al pedirlo.
type arbol struct {
	dirs, perDir, pathLen int
	sinCuenta             bool         // no dice cuántos archivos cuelgan de cada carpeta
	antes                 func(string) // se llama en cada petición

	mu                        sync.Mutex
	calls, inFlight, maxAsked int
}

func (a *arbol) Tree(_ context.Context, _ string, _ uint64, path string) (jigd.Tree, error) {
	n := a.perDir
	if path == "" {
		n = 0
	}
	a.mu.Lock()
	a.calls++
	a.inFlight += n
	a.maxAsked = max(a.maxAsked, a.inFlight)
	a.mu.Unlock()
	defer func() {
		a.mu.Lock()
		a.inFlight -= n
		a.mu.Unlock()
	}()
	if a.antes != nil {
		a.antes(path)
	}
	var tr jigd.Tree
	if path == "" {
		for i := range a.dirs {
			e := jigd.TreeEntry{Path: fmt.Sprintf("d%05d", i), Kind: "dir", LastTx: 1, Files: a.perDir}
			if a.sinCuenta {
				e.Files = 0
			}
			tr.Entries = append(tr.Entries, e)
		}
		return tr, nil
	}
	for i := range a.perDir {
		p := fmt.Sprintf("%s/%07d", path, i)
		p += strings.Repeat("x", max(a.pathLen-len(p), 0))
		h := fmt.Sprintf("%064d", i)
		tr.Entries = append(tr.Entries, jigd.TreeEntry{Path: p, Kind: "file", Hash: &h, Size: 1, LastTx: 1})
	}
	return tr, nil
}

func (a *arbol) n() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.calls
}

func limits(t *testing.T, cache, one int64) {
	t.Helper()
	empty := func() {
		setListLimits(0, minList)
		setListLimits(tope.OwnCaches.Lists, oneList())
	}
	empty()
	setListLimits(cache, one)
	t.Cleanup(empty)
}

func state() (used int64) {
	lists.Lock()
	defer lists.Unlock()
	return lists.used
}

// own pone una memoria de trabajos pesados propia de la prueba y devuelve cómo saber si quedó libre entera.
func own(t *testing.T, total int64) (m *tope.Memory, free func() bool) {
	t.Helper()
	m = tope.NewMemory(total)
	set := func(m *tope.Memory) {
		lists.Lock()
		defer lists.Unlock()
		lists.memory = m
	}
	set(m)
	t.Cleanup(func() { set(tope.Heavy) })
	return m, func() bool {
		release, ok := m.TryLend(total - total/4)
		if ok {
			release()
		}
		return ok
	}
}

// read lee y suelta enseguida: para las pruebas que no miran cuánto dura el uso.
func read(a *arbol, owner uuid.UUID) (*Snapshot, error) {
	s, done, err := Read(context.Background(), a, owner, "p", "p", 1)
	if err == nil {
		done()
	}
	return s, err
}

func TestHugeProjectIsRefused(t *testing.T) {
	limits(t, 30<<20, 32<<20)
	_, free := own(t, 256<<20)
	a := &arbol{dirs: 300, perDir: 1000, pathLen: 1000}
	owner := uuid.New()
	if _, err := read(a, owner); !errors.Is(err, ErrListTooBig) {
		t.Fatalf("300000 archivos: %v", err)
	}
	if a.n() != 1 {
		t.Errorf("la raíz ya dice que no cabe y se hicieron %d peticiones", a.n())
	}
	if _, err := read(a, owner); !errors.Is(err, ErrListTooBig) || a.n() != 1 {
		t.Errorf("segunda vez: %v, %d peticiones", err, a.n())
	}
	// Sin la cuenta por carpeta se corta por lo acumulado: unas 28 carpetas llenan el máximo.
	b := &arbol{dirs: 300, perDir: 1000, pathLen: 1000, sinCuenta: true}
	if _, err := read(b, uuid.New()); !errors.Is(err, ErrListTooBig) {
		t.Fatalf("sin cuenta: %v", err)
	}
	if b.n() > 60 {
		t.Errorf("sin cuenta se siguió leyendo: %d peticiones", b.n())
	}
	// Pocos archivos pero rutas largas: pasa el primer filtro y se corta leyendo, sin pedir muchas carpetas grandes a la vez.
	c := &arbol{dirs: 100, perDir: 1000, pathLen: 1000}
	if _, err := read(c, uuid.New()); !errors.Is(err, ErrListTooBig) {
		t.Fatalf("rutas largas: %v", err)
	}
	if c.maxAsked > walkFiles {
		t.Errorf("%d archivos pedidos a la vez", c.maxAsked)
	}
	if used := state(); used > 30<<20 || !free() {
		t.Errorf("guardado %d, memoria libre %v", used, free())
	}
}

func TestListBiggerThanCacheIsUsedAndNotKept(t *testing.T) {
	limits(t, 1<<20, 32<<20)
	a := &arbol{dirs: 10, perDir: 1000, pathLen: 1000}
	owner := uuid.New()
	for range 2 {
		s, err := read(a, owner)
		if err != nil || len(s.Files) != 10000 {
			t.Fatalf("%v", err)
		}
	}
	if used := state(); used != 0 || a.n() != 22 {
		t.Errorf("guardado %d, %d peticiones", used, a.n())
	}
}

func TestMeasuredBytesCoverTheHeap(t *testing.T) {
	limits(t, 0, 256<<20)
	a := &arbol{dirs: 50, perDir: 1000, pathLen: 1000}
	heap := func() int64 {
		runtime.GC()
		runtime.GC()
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		return int64(m.HeapAlloc)
	}
	before := heap()
	s, err := read(a, uuid.New())
	if err != nil {
		t.Fatal(err)
	}
	grew := heap() - before
	if got := s.bytes(); got < grew*95/100 || got > grew*3/2 {
		t.Errorf("medido %d, el montón creció %d", got, grew)
	}
	runtime.KeepAlive(s)
}

func TestCacheKeepsTheRecentOnesWithinBytes(t *testing.T) {
	a := &arbol{dirs: 1, perDir: 1000, pathLen: 100}
	limits(t, 0, minList)
	s, err := read(a, uuid.New())
	if err != nil {
		t.Fatal(err)
	}
	size := s.bytes() + markerCost
	limits(t, 2*size, minList)
	x, y, z := uuid.New(), uuid.New(), uuid.New()
	for _, o := range []uuid.UUID{x, y, x, z} {
		if _, err := read(a, o); err != nil {
			t.Fatal(err)
		}
	}
	if used := state(); used != 2*size {
		t.Errorf("guardado %d, tope %d", used, 2*size)
	}
	calls := a.n()
	if _, _ = read(a, x); a.n() != calls {
		t.Error("se echó la usada hace poco")
	}
	if _, _ = read(a, y); a.n() == calls {
		t.Error("la menos usada seguía guardada")
	}
}

func TestTwoPeopleShareOneReadAndProjectsDoNotMix(t *testing.T) {
	limits(t, 30<<20, 32<<20)
	a := &arbol{dirs: 4, perDir: 100, pathLen: 100}
	owner := uuid.New()
	var got [2]*Snapshot
	var wg sync.WaitGroup
	for i := range got {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got[i], _ = read(a, owner)
		}()
	}
	wg.Wait()
	if got[0] == nil || got[0] != got[1] || a.n() != 5 {
		t.Fatalf("dos personas: %d peticiones", a.n())
	}
	// Otra fila de proyecto con el mismo nombre (otra organización, o recreado) no recibe esa lista.
	if s, err := read(a, uuid.New()); err != nil || s == got[0] || a.n() != 10 {
		t.Errorf("otro proyecto recibió la lista ajena: %v, %d peticiones", err, a.n())
	}
}

func TestForgetAlsoBeatsAReadInFlight(t *testing.T) {
	limits(t, 30<<20, 32<<20)
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	a := &arbol{dirs: 1, perDir: 10, pathLen: 20}
	a.antes = func(string) {
		first := false
		once.Do(func() { first = true })
		if first {
			close(entered)
			<-release
		}
	}
	owner := uuid.New()
	done := make(chan *Snapshot)
	go func() {
		s, _ := read(a, owner)
		done <- s
	}()
	<-entered
	Forget("p")
	// Quien llega después del borrado no espera a la lectura anterior ni recibe lo suyo.
	nuevo, err := read(a, owner)
	if err != nil {
		t.Fatal(err)
	}
	Forget("p")
	close(release)
	if viejo := <-done; viejo == nil || viejo == nuevo {
		t.Fatal("la lectura en curso tenía que terminar con su propia lista")
	}
	if used := state(); used != 0 {
		t.Errorf("tras olvidar quedan %d bytes guardados", used)
	}
}

func TestBigListsCountWhileReadAndUsed(t *testing.T) {
	limits(t, 1<<20, 32<<20)
	// El reparto sale de MemoryPerSearch: una lista puede llegar a lo que quede tras apartar una búsqueda, y la grande tiene que caber.
	pool := int64(MemoryPerSearch + 20<<20)
	m, free := own(t, pool/3*4)
	others, _ := m.TryLend(pool - 12<<20) // lo que tienen otros: quedan 12 MiB, una lista de unos 12 los pide todos y no caben dos
	left := func() bool {
		release, ok := m.TryLend(12 << 20)
		if ok {
			release()
		}
		return ok
	}
	big := func() *arbol { return &arbol{dirs: 10, perDir: 1000, pathLen: 1000} }
	_, done, err := Read(context.Background(), big(), uuid.New(), "p", "p", 1)
	if err != nil {
		t.Fatal(err)
	}
	if left() {
		t.Error("una lista en uso sin guardar no cuenta")
	}
	if _, err := read(big(), uuid.New()); !errors.Is(err, ErrListBusy) {
		t.Errorf("otra grande con la primera en uso: %v", err)
	}
	if _, err := read(&arbol{dirs: 1, perDir: 100, pathLen: 100}, uuid.New()); err != nil {
		t.Errorf("una pequeña: %v", err)
	}
	done()
	done()
	if !left() {
		t.Error("al soltarla no se devolvió todo")
	}
	if _, err := read(big(), uuid.New()); err != nil {
		t.Errorf("ya libre: %v", err)
	}
	// La que se guarda la cuenta Caches.Lists: no sigue tomando de los trabajos pesados.
	limits(t, 30<<20, 32<<20)
	_, done, err = Read(context.Background(), big(), uuid.New(), "p", "p", 1)
	if err != nil {
		t.Fatal(err)
	}
	defer done()
	if !left() {
		t.Error("la lista guardada se cuenta dos veces")
	}
	others()
	if !free() {
		t.Error("quedó algo tomado")
	}
}

// Con poco que tomar, una lista grande «no cabe»: no se contesta «ocupado» para siempre.
func TestListLimitIsWhatCanBeLent(t *testing.T) {
	limits(t, 1<<20, 256<<20)
	own(t, 64<<20) // 48 MiB, 8 tras una búsqueda: una lista llega a 12
	if _, err := read(&arbol{dirs: 30, perDir: 1000, pathLen: 1000}, uuid.New()); !errors.Is(err, ErrListTooBig) {
		t.Errorf("lista de unos 33 MiB: %v", err)
	}
}

// falla es un árbol cuya primera petición espera y falla.
type falla struct {
	arbol
	once           sync.Once
	entered, abort chan struct{}
}

func (f *falla) Tree(ctx context.Context, project string, tx uint64, path string) (jigd.Tree, error) {
	first := false
	f.once.Do(func() { first = true })
	if first {
		close(f.entered)
		<-f.abort
		return jigd.Tree{}, errors.New("solo de quien leía")
	}
	return f.arbol.Tree(ctx, project, tx, path)
}

func TestWaitersDoNotInheritTheFirstError(t *testing.T) {
	limits(t, 30<<20, 32<<20)
	a := &falla{arbol: arbol{dirs: 1, perDir: 10, pathLen: 20}, entered: make(chan struct{}), abort: make(chan struct{})}
	owner := uuid.New()
	first, second := make(chan error), make(chan error)
	get := func(out chan error) {
		_, done, err := Read(context.Background(), a, owner, "p", "p", 1)
		if err == nil {
			done()
		}
		out <- err
	}
	go get(first)
	<-a.entered
	go get(second)
	for joined := false; !joined; runtime.Gosched() {
		lists.Lock()
		for _, f := range lists.flights {
			joined = f.users == 2
		}
		lists.Unlock()
	}
	close(a.abort)
	if err := <-first; err == nil {
		t.Error("quien leyó tenía que ver su fallo")
	}
	if err := <-second; err != nil {
		t.Errorf("quien esperaba heredó el fallo: %v", err)
	}
}

// El recorrido del árbol es un trabajo masivo: si jig está ocupado espera y sigue, no falla.
func TestWalkWaitsWhenJigIsAtItsLimit(t *testing.T) {
	var tries atomic.Int64
	s, err := Walk(context.Background(), topado{&tries}, "jig", 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Files) != 1 || tries.Load() != 2 {
		t.Fatalf("archivos %d, intentos %d", len(s.Files), tries.Load())
	}
}

type topado struct{ tries *atomic.Int64 }

func (a topado) Tree(context.Context, string, uint64, string) (jigd.Tree, error) {
	if a.tries.Add(1) == 1 {
		return jigd.Tree{}, &jigd.Error{Code: "Busy", Message: "al tope"}
	}
	h := "aa"
	return jigd.Tree{Tx: 1, Entries: []jigd.TreeEntry{{Name: "a.go", Path: "a.go", Kind: "file", Hash: &h, Size: 1}}}, nil
}
