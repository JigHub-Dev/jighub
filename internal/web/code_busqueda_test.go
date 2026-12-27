package web_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"jighub/internal/auth"
	"jighub/internal/codesearch"
	"jighub/internal/codesearch/fakejigd"
	"jighub/internal/config"
	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/web"
)

const busqMain = "package main\n\nimport \"fmt\"\n\n// Servidor atiende peticiones.\nfunc main() {\n\tfmt.Println(\"hola\")\n\tfmt.Println(\"HOLA\")\n}\n\nfunc ServidorHTTP() {}\n"

// busqRepo es un proyecto `jig` de dos cambios con carpetas anidadas, un binario y 45 archivos con la palabra «aguja».
func busqRepo(delay time.Duration) fakejigd.Repo {
	v1 := map[string]string{
		"main.go":           busqMain,
		"README.md":         "# Proyecto\n\nUsa `ServidorHTTP` para servir.\n",
		"internal/web/a.go": "package web\n\nfunc handleA() { TODO() }\n",
		"internal/web/b.go": "package web\n\nfunc handleB() {}\n",
		"internal/db/db.go": "package db\n\nvar id = 1\nvar valid = 2\n",
		"data/blob.bin":     "\x00\x01\x02binario",
		"web/app.min.js":    strings.Repeat("var a=1;", 4000),
		"gen/_templ.go":     "// generado\nfunc hola() {}\n",
		"zz/ver_<b>.txt":    "una <b>etiqueta</b> & más\n",
	}
	for i := 0; i < 45; i++ {
		v1[fmt.Sprintf("agujas/f%02d.txt", i)] = fmt.Sprintf("la aguja número %d\n", i)
	}
	v2 := map[string]string{}
	for k, v := range v1 {
		v2[k] = v
	}
	v2["internal/web/a.go"] = "package web\n\nfunc handleA() { TODO(); otra() }\n"
	v2["nuevo.go"] = "package main\n\nfunc nuevo() {}\n"
	return fakejigd.Repo{Project: "jig", CatDelay: delay, Versions: []fakejigd.Version{
		{Agent: "ana", Motive: "crea", Task: "t1", Files: v1},
		{Agent: "luis", Motive: "cambia a", Task: "t2", Files: v2},
	}}
}

func newBusqEnv(t *testing.T, repo fakejigd.Repo) *env {
	t.Helper()
	pool := dbtest.Pool(t)
	cfg := config.Config{Mode: config.ModeSingle, BaseURL: "http://localhost:8080", OrgSlug: "equipo", OrgName: "Equipo", OrgPublic: true, SyncAll: true, DataDir: t.TempDir()}
	srv, err := web.New(context.Background(), cfg, pool, fakejigd.New(t, repo).Client)
	if err != nil {
		t.Fatal(err)
	}
	srv.Bootstrap(context.Background())
	q := store.New(pool)
	svc, _ := auth.New(pool, q, cfg.BaseURL, false)
	e := &env{srv: srv, h: srv.Handler(), service: svc, q: q, pl: pool}
	e.login(t)
	return e
}

func (e *env) getHX(t *testing.T, path string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(http.MethodGet, "http://localhost:8080"+path, nil)
	r.Header.Set("HX-Request", "true")
	r.AddCookie(e.cookie)
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	return w
}

func notContain(t *testing.T, what, got string, nots ...string) {
	t.Helper()
	for _, n := range nots {
		if strings.Contains(got, n) {
			t.Errorf("%s: sobra %q", what, n)
		}
	}
}

const B = "/equipo/jig/buscar?modo=texto"

func TestCodeTextSearchPage(t *testing.T) {
	e := newBusqEnv(t, busqRepo(0))

	t.Run("vacio y pestañas", func(t *testing.T) {
		b := body(e.get(t, B))
		mustContain(t, "vacío", b, "Busca texto exacto en el código", "Distinguir mayúsculas", "Palabra completa", "Expresión regular", "data-busqueda")
		// sin consulta y sin modo, la pestaña principal es Texto
		mustContain(t, "por defecto", body(e.get(t, "/equipo/jig/buscar")), "Busca texto exacto en el código")
	})

	t.Run("literal con contexto, resaltado y enlace permanente", func(t *testing.T) {
		b := body(e.get(t, B+"&q=hola"))
		mustContain(t, "literal", b,
			"<mark>hola</mark>", "<mark>HOLA</mark>", // sin distinguir mayúsculas
			"2 coincidencias en 1 archivo",
			`href="/equipo/jig/archivo/@2/main.go#L7"`, // la línea de la coincidencia
			"func main() {",                            // contexto de dos líneas antes
			"fmt.Println(&#34;",
			"en <span class=\"mono\">@2</span>")
		notContain(t, "literal", b, "gen/_templ.go") // código generado queda fuera sin ruta:
		mustContain(t, "generados", b, "generados o de dependencias quedan fuera")
	})

	t.Run("mayusculas y palabra completa", func(t *testing.T) {
		b := body(e.get(t, B+"&q=hola&may=1"))
		mustContain(t, "may", b, "<mark>hola</mark>", "1 coincidencia en 1 archivo")
		notContain(t, "may", b, "<mark>HOLA</mark>")
		b = body(e.get(t, B+"&q=id+ruta:db.go&may=1&pal=1"))
		mustContain(t, "palabra", b, "1 coincidencia en 1 archivo")
		b = body(e.get(t, B+"&q=id+ruta:db.go&may=1"))
		mustContain(t, "sin palabra", b, "2 coincidencias en 1 archivo")
	})

	t.Run("regex", func(t *testing.T) {
		b := body(e.get(t, B+"&q="+escURL(`func (handle[AB])\(`)+"&re=1&may=1"))
		mustContain(t, "regex", b, "internal/web/", "a.go", "b.go", "<mark>func handleA(</mark>", "2 coincidencias en 2 archivos")
		// como literal, los mismos caracteres no coinciden y se sugiere la expresión regular
		b = body(e.get(t, B+"&q="+escURL(`func (handle[AB])\(`)))
		mustContain(t, "sugerencia", b, "Sin coincidencias", "Parece una expresión regular", "Buscar como expresión regular")
	})

	t.Run("regex invalido se explica", func(t *testing.T) {
		w := e.get(t, B+"&q="+escURL("(abc")+"&re=1")
		b := body(w)
		if w.Code != 200 {
			t.Fatalf("código %d", w.Code)
		}
		mustContain(t, "error", b, "Falta cerrar un paréntesis", `role="alert"`, `aria-invalid="true"`, "\\(")
		notContain(t, "error", b, "Sin coincidencias")
		b = body(e.get(t, B+"&q="+escURL(`(?=x)`)+"&re=1"))
		mustContain(t, "RE2", b, "RE2", "no existe")
	})

	t.Run("filtros", func(t *testing.T) {
		b := body(e.get(t, B+"&q="+escURL("func ruta:internal/web")+"&may=1"))
		mustContain(t, "ruta", b, "a.go", "b.go", "2 coincidencias en 2 archivos")
		notContain(t, "ruta", b, "main.go")
		b = body(e.get(t, B+"&q="+escURL("func -ruta:internal ruta:*.go")+"&may=1"))
		mustContain(t, "-ruta", b, "main.go", "nuevo.go")
		notContain(t, "-ruta", b, "handleA")
		b = body(e.get(t, B+"&q="+escURL("Servidor lenguaje:markdown")))
		mustContain(t, "lenguaje", b, "README.md", "1 coincidencia en 1 archivo")
		b = body(e.get(t, B+"&q="+escURL("func agente:luis")+"&may=1"))
		mustContain(t, "agente", b, "a.go")
		notContain(t, "agente", b, "main.go")
		b = body(e.get(t, B+"&q="+escURL("func lenguaje:klingon")))
		mustContain(t, "lenguaje desconocido", b, "No conozco el lenguaje")
		b = body(e.get(t, B+"&q="+escURL("ruta:*.go")))
		mustContain(t, "solo filtros", b, "Falta el texto que buscar")
		// con ruta: explícita sí aparece el código generado
		b = body(e.get(t, B+"&q="+escURL("hola ruta:gen")))
		mustContain(t, "generado", b, "_templ.go")
	})

	t.Run("@N antiguo y por venir", func(t *testing.T) {
		b := body(e.get(t, B+"&q="+escURL("otra()")))
		mustContain(t, "punta", b, "a.go", "<mark>otra()</mark>")
		b = body(e.get(t, B+"&q="+escURL("otra()")+"&en=@1"))
		mustContain(t, "@1", b, "Sin coincidencias", `<span class="mono">@1</span>`, "la punta es @2")
		notContain(t, "@1", b, "<mark>otra()</mark>")
		b = body(e.get(t, B+"&q="+escURL("nuevo")+"&en=1"))
		mustContain(t, "nuevo.go no existe en @1", b, "Sin coincidencias")
		b = body(e.get(t, B+"&q=x&en=@9"))
		mustContain(t, "futuro", b, "@9 todavía no existe")
		b = body(e.get(t, B+"&q=x&en=abc"))
		mustContain(t, "mal escrito", b, "no es un @N")
		// los enlaces permanentes llevan el @N que se buscó
		b = body(e.get(t, B+"&q=handleB&en=@1"))
		mustContain(t, "perma", b, "/equipo/jig/archivo/@1/internal/web/b.go#L3")
	})

	t.Run("binarios y minificados omitidos", func(t *testing.T) {
		b := body(e.get(t, B+"&q=binario"))
		mustContain(t, "binario", b, "Sin coincidencias", "Se omitieron 2 archivos de este árbol: 1 binario, 1 minificado")
		b = body(e.get(t, B+"&q="+escURL("var a=1")))
		mustContain(t, "minificado", b, "Sin coincidencias")
	})

	t.Run("HTML escapado", func(t *testing.T) {
		b := body(e.get(t, B+"&q="+escURL("<b>")))
		mustContain(t, "escape", b, "<mark>&lt;b&gt;</mark>etiqueta&lt;/b&gt; &amp; más", "ver_&lt;b&gt;.txt")
		notContain(t, "escape", b, "<b>etiqueta</b>")
	})

	t.Run("paginacion", func(t *testing.T) {
		b := body(e.get(t, B+"&q=aguja"))
		mustContain(t, "p1", b, "45 coincidencias en 45 archivos", "Página 1 de 3", "agujas/f00.txt", "agujas/f19.txt", `rel="next"`)
		notContain(t, "p1", b, "agujas/f20.txt")
		b = body(e.get(t, B+"&q=aguja&pagina=3"))
		mustContain(t, "p3", b, "Página 3 de 3", "agujas/f44.txt", `rel="prev"`, "agujas/f40.txt")
		notContain(t, "p3", b, "agujas/f39.txt")
		// una página fuera de rango se acota
		mustContain(t, "p9", body(e.get(t, B+"&q=aguja&pagina=9")), "Página 3 de 3")
	})

	t.Run("modo automatico y paleta", func(t *testing.T) {
		mustContain(t, "código → texto", body(e.get(t, "/equipo/jig/buscar?q="+escURL("func main()"))), "Distinguir mayúsculas")
		if w := e.get(t, "/equipo/jig/buscar?q=func"); w.Header().Get("Location") != "/equipo/jig/buscar?modo=texto&q=func" {
			t.Errorf("palabras sin modelo → texto: %d %q", w.Code, w.Header().Get("Location"))
		}
		mustContain(t, "etiqueta sigue yendo a la combinada", body(e.get(t, "/equipo/jig/buscar?q=etiqueta:no-existe")), "No existe la etiqueta")
		mustContain(t, "paleta vacía", body(e.get(t, "/paleta?en=equipo/jig&q=")), "Buscar texto exacto…", "modo=texto")
		mustContain(t, "paleta con texto", body(e.get(t, "/paleta?en=equipo/jig&q=hola")), "Buscar texto exacto…", "q=hola")
	})
}

func escURL(s string) string {
	r := strings.NewReplacer("%", "%25", "&", "%26", "#", "%23", "+", "%2B", " ", "+", "?", "%3F", "\\", "%5C", "<", "%3C", ">", "%3E", "\"", "%22")
	return r.Replace(s)
}

// Sin cola de trabajos, un @N sin indexar muestra el avance y la página se sondea sola hasta que termina.
func TestCodeTextSearchIndexingPoll(t *testing.T) {
	restore := web.SetTextIndexBudget(150 * time.Millisecond)
	defer restore()
	repo := busqRepo(40 * time.Millisecond) // 45+ lecturas de 40 ms con 4 en paralelo: no caben en 150 ms
	e := newBusqEnv(t, repo)
	b := body(e.get(t, B+"&q=aguja"))
	mustContain(t, "indexando", b, "Indexando @2", `hx-get="`, `hx-trigger="load delay:1500ms"`, "<progress", `aria-busy="true"`, "contenidos")
	notContain(t, "indexando", b, "45 coincidencias")
	// Se leen por tandas: una petición cortada no guarda la tanda a medias, así que el sondeo necesita que quepa entera.
	web.SetTextIndexBudget(5 * time.Second)
	// el sondeo pide el fragmento (sin la página entera)
	var last string
	for i := 0; i < 60; i++ {
		w := e.getHX(t, B+"&q=aguja&parcial=1")
		last = body(w)
		notContain(t, "fragmento", last, "<html", "Distinguir mayúsculas")
		if !strings.Contains(last, "Indexando") {
			break
		}
	}
	mustContain(t, "terminó", last, "45 coincidencias en 45 archivos", `id="busq-res"`)
	notContain(t, "terminó", last, "hx-trigger")
}

// Sin cuenta y a la vez: los patrones que piden cientos de megas se rechazan asignando poco, y la búsqueda normal sigue.
func TestCodeTextSearchHostileRegex(t *testing.T) {
	e := newBusqEnv(t, busqRepo(0))
	get := func(n int, q string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, "http://localhost:8080"+B+"&re=1&q="+escURL(q), nil)
		r.RemoteAddr = fmt.Sprintf("10.1.%d.%d:4000", n/250, n%250+1)
		w := httptest.NewRecorder()
		e.h.ServeHTTP(w, r)
		return w
	}
	if _, err := e.pl.Exec(context.Background(), `UPDATE projects SET visibility='public' WHERE slug='jig'`); err != nil {
		t.Fatal(err)
	}
	mustContain(t, "normal sin cuenta", body(get(0, `func (handle[AB])\(`)), "2 coincidencias en 2 archivos")
	hostiles := []string{"(?:" + strings.Repeat("a*", 245) + "){1000}", strings.Repeat("[B-𞥃]", 62), strings.Repeat(`\pL`, 166)}
	const n = 24
	answers := make([]*httptest.ResponseRecorder, n)
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			answers[i] = get(i+1, hostiles[i%len(hostiles)])
		}()
	}
	wg.Wait()
	runtime.ReadMemStats(&after)
	rejected := 0
	for _, w := range answers {
		b := body(w)
		if strings.Contains(b, "La expresión es demasiado grande") {
			rejected++
		} else if !strings.Contains(b, "demasiadas búsquedas") {
			t.Errorf("respuesta %d sin negativa: %.200s", w.Code, b)
		}
	}
	if rejected == 0 {
		t.Error("ninguna llegó a mirarse")
	}
	// El tope es para las 24 páginas enteras; antes, cada una de las de estrellas asignaba más de 100 MB.
	if got := after.TotalAlloc - before.TotalAlloc; got > 96<<20 {
		t.Errorf("%d peticiones hostiles asignaron %d MB", n, got>>20)
	}
	mustContain(t, "después", body(get(100, `func (handle[AB])\(`)), "2 coincidencias en 2 archivos")
}

// Un archivo de más de 1 MiB no se busca, y la página lo dice haya o no resultados.
func TestSearchSaysWhatItSkips(t *testing.T) {
	big := strings.Repeat("relleno relleno\n", codesearch.MaxIndexBytes/16+1) + "escondida\n"
	e := newBusqEnv(t, fakejigd.Repo{Project: "jig", Versions: []fakejigd.Version{
		{Agent: "ana", Motive: "crea", Task: "t1", Files: map[string]string{"grande.txt": big, "chico.txt": "visible\n"}},
	}})
	mustContain(t, "sin coincidencias", body(e.get(t, B+"&q=escondida")), "No hay coincidencias", "1 de más de 1 MiB")
	mustContain(t, "con resultados", body(e.get(t, B+"&q=visible")), "<mark>visible</mark>", "1 de más de 1 MiB")
}

// Lo que no cabe en el índice del proyecto no se busca, y la página no dice «no hay coincidencias» como si lo hubiera mirado.
func TestSearchSaysWhatDoesNotFit(t *testing.T) {
	codesearch.SetMaxProjectBytes(20)
	defer codesearch.SetMaxProjectBytes(0)
	e := newBusqEnv(t, fakejigd.Repo{Project: "jig", Versions: []fakejigd.Version{
		{Agent: "ana", Motive: "crea", Task: "t1", Files: map[string]string{"grande.txt": strings.Repeat("relleno\n", 10) + "escondida\n", "chico.txt": "visible\n"}},
	}})
	b := body(e.get(t, B+"&q=escondida"))
	mustContain(t, "fuera del tope", b, "Resultado parcial: no se buscó en todos los archivos", "No se buscó en 1 archivo")
	notContain(t, "fuera del tope", b, "No hay coincidencias")
	mustContain(t, "lo que cabe", body(e.get(t, B+"&q=visible")), "<mark>visible</mark>", "No se buscó en 1 archivo")
}

// El filtro por agente se aplica antes del tope de archivos: lo que escribió puede ordenar detrás de los primeros treinta.
func TestMeaningSearchFiltersBeforeCapping(t *testing.T) {
	e := newBusqEnv(t, busqRepo(0))
	b := body(e.get(t, "/equipo/jig/buscar?modo=significado&q="+escURL("agente:luis ruta:.")))
	mustContain(t, "agente detrás del tope", b, "internal/web/a.go", "nuevo.go")
	notContain(t, "agente detrás del tope", b, "No encontramos nada")
}

// Sin la ficha del cambio que tocó un archivo no se sabe de quién es: agente: lo dice en vez de darlo por «sin coincidencias».
func TestTextSearchSaysWhenHistoryIsMissing(t *testing.T) {
	e := newBusqEnv(t, busqRepo(0))
	e.get(t, B+"&q=func") // pone al día el índice del tronco
	if _, err := e.pl.Exec(context.Background(), `DELETE FROM trunk_index WHERE tx = 1`); err != nil {
		t.Fatal(err)
	}
	b := body(e.get(t, B+"&q="+escURL("func agente:ana")))
	mustContain(t, "historia incompleta", b, "Resultado parcial", "aún no está indexada del todo")
	notContain(t, "historia incompleta", b, "No hay coincidencias")
}

// Una página de resultados no pesa más que su tope (con él cabe en lo que sigue apartado mientras se envía), y lo dice.
func TestSearchPageIsBounded(t *testing.T) {
	var wide strings.Builder
	for i := range 2500 {
		if i%5 == 0 {
			wide.WriteString("x" + strings.Repeat(`"`, 300) + "\n")
		} else {
			wide.WriteString(strings.Repeat(`"`, 100) + "\n")
		}
	}
	e := newBusqEnv(t, fakejigd.Repo{Project: "jig", Versions: []fakejigd.Version{
		{Agent: "ana", Motive: "crea", Task: "t1", Files: map[string]string{"ancho.txt": wide.String(), "chico.txt": "visible\n"}},
	}})
	for range 2 { // la segunda sale del resultado guardado, que el recorte no toca
		b := body(e.get(t, B+"&re=1&q="+escURL("x.*")))
		mustContain(t, "página grande", b, "aquí solo las primeras líneas", "de algunos archivos se ven solo las primeras líneas")
		if len(b) > 2<<20+200<<10 {
			t.Errorf("la página pesa %d bytes", len(b))
		}
	}
	notContain(t, "página corriente", body(e.get(t, B+"&q=visible")), "solo las primeras líneas")
}

// Con el motor nuevo contestando no se espera a que PostgreSQL indexe el árbol: aquí tardaría más que la petición.
func TestTextSearchEngineDoesNotWaitForIndex(t *testing.T) {
	codesearch.SetSecond("engine")
	t.Cleanup(func() { codesearch.SetSecond("postgres") })
	repo := busqRepo(time.Second)
	repo.Answer = func(op string, _ map[string]any) (any, *jigd.Error, bool) {
		if op != "code_search" {
			return nil, nil, false
		}
		line := map[string]any{"n": 1, "text": "del motor", "spans": [][2]int{{4, 9}}, "matches": 1}
		return map[string]any{"state": "ready", "at": 2, "cut": "", "next": "",
			"files": []any{map[string]any{"path": "main.go", "more": false, "lines": []any{line}}}}, nil, true
	}
	e := newBusqEnv(t, repo)
	mustContain(t, "motor", body(e.get(t, B+"&q=motor")), "del <mark>motor</mark>", "1 coincidencia en 1 archivo")
}
