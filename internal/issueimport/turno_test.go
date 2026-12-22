package issueimport

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/conv"
)

// El puesto va a quien lleva más sin él, no a quien llegó antes.
func TestTurnGoesToWhoWaitedLongest(t *testing.T) {
	g := &gate{}
	a, b, c := uuid.New(), uuid.New(), uuid.New()
	ctx := context.Background()
	order := make(chan uuid.UUID, 3)
	enter := func(who uuid.UUID, queued int) {
		go func() {
			if err := g.take(ctx, who); err != nil {
				return
			}
			order <- who
			g.leave()
		}()
		for {
			g.mu.Lock()
			n := len(g.queue)
			g.mu.Unlock()
			if n == queued {
				return
			}
			time.Sleep(time.Millisecond)
		}
	}
	for _, who := range []uuid.UUID{b, a} { // b y a ya han tenido turno, b hace más
		if err := g.take(ctx, who); err != nil {
			t.Fatal(err)
		}
		g.leave()
	}
	if err := g.take(ctx, uuid.New()); err != nil {
		t.Fatal(err)
	}
	enter(a, 1)
	enter(b, 2)
	enter(c, 3) // c no ha tenido ninguno
	g.leave()
	if got := []uuid.UUID{<-order, <-order, <-order}; got[0] != c || got[1] != b || got[2] != a {
		t.Fatalf("orden: %v (a=%v b=%v c=%v)", got, a, b, c)
	}
}

// Dos cuentas con importaciones sin fin (unas contra un origen rápido, otras contra uno que no contesta) no frenan a una tercera, y
// las que no acaban se pueden cancelar.
func TestEndlessImportsDoNotStopAThirdOne(t *testing.T) {
	answer := make(chan struct{})
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/issues") {
			_, _ = w.Write([]byte("{}"))
			return
		}
		if strings.Contains(r.URL.Path, "/slow/") {
			select {
			case <-answer:
			case <-r.Context().Done():
			}
			return
		}
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		if strings.Contains(r.URL.Path, "/endless/") {
			w.Header().Set("Link", "<"+srv.URL+r.URL.Path+"?per_page=100&page="+strconv.Itoa(page+1)+`>; rel="next"`)
		}
		_, _ = w.Write([]byte(`[{"number":1,"pull_request":{}},{"number":2,"pull_request":{}}]`))
	}))
	defer srv.Close()
	defer close(answer)

	m := NewManager(nil)
	m.GitHubBase = srv.URL
	start := func(repo string) Run {
		t.Helper()
		run, err := m.Start(context.Background(), conv.Project{ID: uuid.New(), OrgID: uuid.New()}, StartInput{Kind: KindGitHub, Repo: repo, ByID: uuid.New()})
		if err != nil {
			t.Fatal(err)
		}
		return run
	}
	var endless []string
	for _, repo := range []string{"endless/a", "endless/b", "slow/a", "slow/b"} {
		endless = append(endless, start(repo).ID)
	}
	third := start("small/c")
	if !m.Wait(third.ID, 20*time.Second) {
		r, _ := m.Get(third.ID)
		t.Fatalf("la tercera no avanza: %+v", r)
	}
	if r, _ := m.Get(third.ID); r.Status != Done || r.Skipped != 2 {
		t.Fatalf("la tercera: %+v", r)
	}
	for _, id := range endless {
		m.Cancel(id)
		if !m.Wait(id, 20*time.Second) {
			t.Fatalf("no se canceló: %s", id)
		}
		if r, _ := m.Get(id); r.Status == Running || (r.Status == Failed && !strings.Contains(r.Message, "cancelada")) {
			t.Fatalf("tras cancelar: %+v", r)
		}
	}
}

// Con los puestos llenos, la petición de una persona que falla no corta la importación de otra, que termina; una que sí vale corta
// la que lleva más sin avanzar, no la más vieja si avanza.
func TestOnlyAGoodRequestCutsTheStalestRun(t *testing.T) {
	answer := make(chan struct{})
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		issues := strings.HasSuffix(r.URL.Path, "/issues") && r.URL.Path != "/search/issues" // la cuenta del total, no
		switch {
		case strings.Contains(r.URL.Path, "/nothing/"):
			w.WriteHeader(http.StatusNotFound)
		case !issues:
			_, _ = w.Write([]byte("{}"))
		case strings.Contains(r.URL.Path, "/moving/"):
			page, _ := strconv.Atoi(r.URL.Query().Get("page"))
			time.Sleep(5 * time.Millisecond)
			w.Header().Set("Link", "<"+srv.URL+r.URL.Path+"?per_page=100&page="+strconv.Itoa(page+1)+`>; rel="next"`)
			_, _ = w.Write([]byte(`[{"number":1,"pull_request":{}}]`))
		case strings.Contains(r.URL.Path, "/finishes/"):
			select {
			case <-answer:
				_, _ = w.Write([]byte("[]"))
			case <-r.Context().Done():
			}
		default:
			<-r.Context().Done()
		}
	}))
	defer srv.Close()
	m := NewManager(nil)
	m.GitHubBase = srv.URL
	var clock atomic.Int64
	clock.Store(time.Now().UnixNano())
	m.Now = func() time.Time { return time.Unix(0, clock.Load()) }
	start := func(repo string) (Run, error) {
		return m.Start(context.Background(), conv.Project{ID: uuid.New(), OrgID: uuid.New()}, StartInput{Kind: KindGitHub, Repo: repo, ByID: uuid.New()})
	}
	var ids []string
	for _, repo := range []string{"moving/a", "silent/b", "finishes/c", "silent/d", "silent/e", "silent/f"} {
		run, err := start(repo)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, run.ID)
		clock.Add(int64(time.Second))
	}
	if _, err := start("a/b"); !errors.Is(err, ErrTooMany) {
		t.Fatalf("recién llenas: %v", err)
	}
	clock.Add(int64(crowdedAfter))
	if _, err := start("nothing/here"); err == nil || errors.Is(err, ErrTooMany) {
		t.Fatalf("el origen no existe: %v", err)
	}
	for _, id := range ids {
		if r, _ := m.Get(id); r.Status != Running {
			t.Fatalf("una petición que falla no corta a nadie: %+v", r)
		}
	}
	close(answer)
	if !m.Wait(ids[2], 20*time.Second) {
		t.Fatal("la de la otra persona no terminó")
	}
	if r, _ := m.Get(ids[2]); r.Status != Done {
		t.Fatalf("la de la otra persona: %+v", r)
	}
	if _, err := start("silent/g"); err != nil { // ocupa el hueco que dejó
		t.Fatal(err)
	}
	before, _ := m.Get(ids[0])
	for end := time.Now().Add(20 * time.Second); ; time.Sleep(10 * time.Millisecond) { // la primera avanza ya con la hora nueva
		if r, _ := m.Get(ids[0]); r.Skipped >= before.Skipped+2 {
			break
		} else if time.Now().After(end) {
			t.Fatalf("la que avanza no avanza: %+v", r)
		}
	}
	if _, err := start("silent/h"); err != nil {
		t.Fatal(err)
	}
	if !m.Wait(ids[1], 20*time.Second) {
		t.Fatal("no se cortó la que lleva más sin avanzar")
	}
	if r, _ := m.Get(ids[1]); r.Status != Failed || !strings.Contains(r.Message, "otras esperando") {
		t.Fatalf("la cortada: %+v", r)
	}
	if r, _ := m.Get(ids[0]); r.Status != Running {
		t.Fatalf("la que avanza sigue: %+v", r)
	}
	m.mu.Lock()
	var left []string
	for id := range m.runs {
		left = append(left, id)
	}
	m.mu.Unlock()
	for _, id := range left {
		m.Cancel(id)
		if !m.Wait(id, 20*time.Second) {
			t.Fatalf("no se canceló %s", id)
		}
	}
}

// Las comprobaciones lentas de una misma dirección no ocupan todas, y cancelar una mientras se comprueba no corta a nadie.
func TestSlowChecksPerAddressAndCancelWhileChecking(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, "/slow/"):
			select {
			case <-release:
				_, _ = w.Write([]byte("{}"))
			case <-r.Context().Done():
			}
		case strings.HasSuffix(r.URL.Path, "/issues") && r.URL.Path != "/search/issues":
			<-r.Context().Done()
		default:
			_, _ = w.Write([]byte("{}"))
		}
	}))
	defer srv.Close()
	m := NewManager(nil)
	m.GitHubBase = srv.URL
	var clock atomic.Int64
	clock.Store(time.Now().UnixNano())
	m.Now = func() time.Time { return time.Unix(0, clock.Load()) }
	start := func(repo, from string) (Run, error) {
		return m.Start(context.Background(), conv.Project{ID: uuid.New(), OrgID: uuid.New()}, StartInput{Kind: KindGitHub, Repo: repo, ByID: uuid.New(), From: from})
	}
	var ids []string
	for _, repo := range []string{"silent/a", "silent/b", "silent/c", "silent/d", "silent/e", "silent/f"} {
		run, err := start(repo, "")
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, run.ID)
	}
	clock.Add(int64(crowdedAfter) + int64(time.Second))
	checking := func() (found []string) {
		m.mu.Lock()
		defer m.mu.Unlock()
		for id, x := range m.runs {
			if x.checking.Load() {
				found = append(found, id)
			}
		}
		return found
	}
	done := make(chan error, maxCheckingPerAddress)
	for range maxCheckingPerAddress {
		go func() {
			_, err := start("slow/repo", "192.0.2.1")
			done <- err
		}()
	}
	for end := time.Now().Add(20 * time.Second); len(checking()) < maxCheckingPerAddress; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("no llegaron a comprobarse")
		}
	}
	if _, err := start("slow/repo", "192.0.2.1"); !errors.Is(err, ErrTooMany) {
		t.Fatalf("la misma dirección no ocupa más: %v", err)
	}
	cancelled := checking()
	for _, id := range cancelled {
		if !m.Cancel(id) {
			t.Fatalf("no se canceló %s", id)
		}
	}
	close(release)
	for range maxCheckingPerAddress {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range ids {
		if r, _ := m.Get(id); r.Status != Running {
			t.Fatalf("cancelar una comprobación no corta a nadie: %+v", r)
		}
	}
	for _, id := range append(ids, cancelled...) {
		m.Cancel(id)
		if !m.Wait(id, 20*time.Second) {
			t.Fatalf("no terminó %s", id)
		}
	}
}
