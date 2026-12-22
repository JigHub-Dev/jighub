//go:build ataque

package web_test

// Condición para quitar el bloqueo de la búsqueda con regex (D92): 8 personas buscando a la vez los peores patrones en los árboles
// extremos, contra el servidor de verdad (PostgreSQL, índice, huecos, tope.Heavy, plantilla) con los límites de producción, y una
// novena persona que tiene que seguir atendida. Solo Linux. Se corre así, fuera de la batería:
//
//	AZAR_ATAQUE=1 GOMEMLIMIT=350MiB systemd-run --user --scope -p MemoryMax=768M -p MemorySwapMax=0 ./web.test \
//		-test.run '^TestSearchUnderAttack$' -test.v

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"runtime/debug"
	"strings"
	"sync"
	"testing"
	"time"

	"jighub/internal/codesearch/fakejigd"
	"jighub/internal/store"
	"jighub/internal/tope"
)

func attackTrees() map[string]string {
	files := map[string]string{}
	add := func(dir string, n int, gen func(i int) string) {
		for i := range n {
			files[fmt.Sprintf("%s/f%03d.txt", dir, i)] = gen(i)
		}
	}
	line := func(c string, n int) string { return strings.Repeat(c, n) + "\n" }
	// cada archivo lleva su número para que ninguno comparta contenido con otro
	own := func(body string) func(int) string {
		return func(i int) string { return fmt.Sprintf("#%d\n%s", i, body) }
	}
	add("lleno", 64, own(strings.Repeat(line("abcdefgh ", 11), 520)))
	add("denso", 64, own(strings.Repeat(line("a", 99), 500)))
	add("contexto", 64, own(strings.Repeat(line("a", 99)+strings.Repeat(line("#", 99), 4), 500)))
	add("largas", 32, own(strings.Repeat(line("a", 1000), 500)))
	add("mib", 24, own(strings.Repeat(line("a", 99), 10480)))
	add("vacias", 8, own(strings.Repeat("a\n", 524000)))
	add("saltos", 8, own(strings.Repeat("\n", 1<<20-100)+"a"))
	add("grandes", 3, own(strings.Repeat(line("a", 99), 16000)))
	add("codigo", 40, func(i int) string {
		return fmt.Sprintf("package p%d\n\n// la aguja número %d\nfunc f%d() {}\n", i, i, i)
	})
	return files
}

func kb(path, field string) int64 {
	b, _ := os.ReadFile(path)
	s := string(b)
	if field != "" {
		_, rest, ok := strings.Cut(s, field)
		if !ok {
			return -1
		}
		s = rest
	}
	var n int64
	fmt.Sscan(s, &n)
	return n
}

func outcome(w *httptest.ResponseRecorder) string {
	if w.Code != http.StatusOK && w.Code != http.StatusTooManyRequests { // sin cuota: 429 con la página de búsqueda
		return fmt.Sprintf("HTTP %d", w.Code)
	}
	b := w.Body.String()
	for _, k := range []struct{ has, name string }{
		{"Hay demasiadas búsquedas a la vez", "inténtalo de nuevo"},
		{"Has gastado mucho tiempo", "sin cuota"},
		{"busq-parcial", "cortada"},
		{"La expresión es demasiado grande", "patrón grande"},
		{"busq-indexando", "indexando"},
		{"No hay coincidencias", "sin coincidencias"},
		{"busq-resumen", "resultados"},
	} {
		if strings.Contains(b, k.has) {
			return k.name
		}
	}
	return "otra"
}

func TestSearchUnderAttack(t *testing.T) {
	if os.Getenv("AZAR_ATAQUE") == "" {
		t.Skip("sin AZAR_ATAQUE")
	}
	e := newBusqEnv(t, fakejigd.Repo{Project: "jig", Versions: []fakejigd.Version{{Agent: "ana", Motive: "crea", Task: "t1", Files: attackTrees()}}})
	get := func(c *http.Cookie, q string, re bool) string {
		v := url.Values{"modo": {"texto"}, "q": {q}}
		if re {
			v.Set("re", "1")
		}
		r := httptest.NewRequest(http.MethodGet, "http://localhost:8080/equipo/jig/buscar?"+v.Encode(), nil)
		r.AddCookie(c)
		w := httptest.NewRecorder()
		e.h.ServeHTTP(w, r)
		return outcome(w)
	}
	user := func(handle string) *http.Cookie {
		u, err := e.q.CreateUser(context.Background(), store.CreateUserParams{Handle: handle, DisplayName: handle})
		if err != nil {
			t.Fatal(err)
		}
		if err := e.q.AddOrgMember(context.Background(), store.AddOrgMemberParams{OrgID: mustOrg(t, e).ID, UserID: u.ID, Role: "contributor"}); err != nil {
			t.Fatal(err)
		}
		return e.loginAs(t, handle)
	}
	p, err := e.q.GetProject(context.Background(), store.GetProjectParams{OrgID: mustOrg(t, e).ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.q.SetProjectVisibility(context.Background(), store.SetProjectVisibilityParams{ID: p.ID, Visibility: "public"}); err != nil {
		t.Fatal(err)
	}
	indexer := user("indexa")
	for i := 0; ; i++ {
		got := get(indexer, "aguja ruta:codigo/", false)
		if got == "resultados" {
			break
		}
		if i > 300 {
			t.Fatal("no termina de indexar: " + got)
		}
	}
	var attackers []*http.Cookie
	for i := range 8 {
		attackers = append(attackers, user(fmt.Sprintf("ataca%d", i)))
	}
	victim := user("victima")

	queries := []struct {
		q  string
		re bool
	}{
		{"a", false}, {".", true}, {".?", true}, {"(?s).", true}, {"(?:(?m)^)??.?", true}, {`\pL{490}|a`, true},
		{"[" + strings.Repeat(`\pL`, 20) + "]{480}|a", true}, {`(?:(?:\P{Cn}){3})\b\p{Lu}|a`, true}, {`(?:a*){240}a`, true}, {"#|a", true},
		// sin aciertos o casi: leen el árbol entero, tanda a tanda
		{"noesta", false}, {`a{400}b`, true}, {`(?:a?){240}b`, true}, {`z{3}[0-9]+`, true},
	}
	trees := []string{"lleno/", "denso/", "contexto/", "largas/", "mib/", "vacias/", "saltos/", "grandes/"}

	debug.FreeOSMemory()
	reset := os.WriteFile("/proc/self/clear_refs", []byte("5"), 0)
	base := kb("/proc/self/status", "VmRSS:")
	t.Logf("reparto pesado %d MB; residente antes del ataque %d MB (con los árboles de prueba dentro)", tope.Heavy.Total()>>20, base>>10)

	var mu sync.Mutex
	seen := map[string]int{}
	count := func(who, got string) {
		mu.Lock()
		defer mu.Unlock()
		seen[who+": "+got]++
	}
	var wg sync.WaitGroup
	done := make(chan struct{})
	// Lo más que se vio apartado en tope.Heavy (solo para anotarlo: es una muestra, no una afirmación).
	held := int64(0)
	sampled := make(chan struct{})
	go func() {
		defer close(sampled)
		for {
			var b strings.Builder
			tope.Heavy.WriteMetrics(&b)
			_, v, _ := strings.Cut(b.String(), `used_bytes{part="request"} `)
			var n int64
			fmt.Sscan(v, &n)
			held = max(held, n)
			select {
			case <-done:
				return
			case <-time.After(time.Millisecond):
			}
		}
	}()
	for i, c := range attackers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for k := range 42 {
				q := queries[(i+k)%len(queries)]
				// El filtro inútil distinto en cada petición evita la memoria de resultados.
				count("ataque", get(c, fmt.Sprintf("%s ruta:%s -ruta:zz%d.%d", q.q, trees[(i*3+k)%len(trees)], i, k), q.re))
			}
		}()
	}
	go func() { wg.Wait(); close(done) }()
	asked := 0
	for running := true; running; asked++ {
		got := get(victim, fmt.Sprintf("aguja ruta:codigo/ -ruta:zz%d", asked), false)
		count("víctima", got)
		if w := e.get(t, "/equipo/jig/archivo/codigo/f000.txt"); w.Code != http.StatusOK {
			count("víctima página", fmt.Sprintf("HTTP %d", w.Code))
		} else {
			count("víctima página", "200")
		}
		// A ritmo de persona: sin pausa lo que responde es el freno de peticiones (429), no la búsqueda.
		select {
		case <-done:
			running = false
		case <-time.After(300 * time.Millisecond):
		}
	}
	<-sampled
	t.Logf("apartado máximo visto en tope.Heavy: %d MB", held>>20)
	peak := int64(-1)
	if reset == nil {
		peak = kb("/proc/self/status", "VmHWM:")
	}
	cg, _ := os.ReadFile("/proc/self/cgroup")
	_, path, _ := strings.Cut(strings.TrimSpace(string(cg)), "0::")
	dir := "/sys/fs/cgroup" + path
	t.Logf("PICO residente durante el ataque %d MB; pico del cgroup (desde el arranque) %d MB de %d MB", peak>>10, kb(dir+"/memory.peak", "")>>20, kb(dir+"/memory.max", "")>>20)
	events, _ := os.ReadFile(dir + "/memory.events")
	t.Logf("cgroup: %s", strings.Join(strings.Fields(string(events)), " "))
	for k, n := range seen {
		t.Logf("%s = %d", k, n)
	}
	// La víctima gasta su propia cuota al cabo de muchas búsquedas; antes de eso todas tienen que responder.
	if seen["víctima: resultados"] == 0 {
		t.Errorf("la otra persona no quedó atendida: %v", seen)
	}
	for k := range seen {
		if strings.HasSuffix(k, "otra") || strings.HasSuffix(k, "HTTP 500") || strings.HasSuffix(k, "indexando") {
			t.Errorf("respuesta inesperada: %s", k)
		}
	}
}
