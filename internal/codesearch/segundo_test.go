package codesearch

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/authz"
	"jighub/internal/codesearch/fakejigd"
	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/obs"
	"jighub/internal/store"
)

// Cadenas que no salen en ningún otro sitio: si aparecen en un registro o una métrica, se han filtrado.
const (
	segundoBuscado  = "agujaunica"
	segundoRuta     = "rutaunica.txt"
	segundoProyecto = "proyectounico"
)

type segundoCaso struct {
	pool  *pgxpool.Pool
	org   string
	pid   uuid.UUID
	files []File
}

type contesta = func(op string, args map[string]any) (any, *jigd.Error, bool)

func segundoRepo(answer contesta) fakejigd.Repo {
	return fakejigd.Repo{Project: segundoProyecto, Answer: answer, Versions: []fakejigd.Version{{Agent: "ana", Files: map[string]string{
		segundoRuta: "uno " + segundoBuscado + "\n",
		"b.txt":     segundoBuscado + " dos\n",
	}}}}
}

// nuevoSegundo deja un proyecto privado con su índice de PostgreSQL al día.
func nuevoSegundo(t *testing.T, mode string) *segundoCaso {
	t.Helper()
	ctx := context.Background()
	c := &segundoCaso{pool: dbtest.Pool(t), org: "o" + uuid.NewString()[:8]}
	var org uuid.UUID
	if err := c.pool.QueryRow(ctx, `INSERT INTO organizations (slug, name, private) VALUES ($1, 'Equipo', false) RETURNING id`, c.org).Scan(&org); err != nil {
		t.Fatal(err)
	}
	if err := c.pool.QueryRow(ctx, `INSERT INTO projects (org_id, slug, name, jigd_project) VALUES ($1, 'jig', 'jig', $2) RETURNING id`, org, segundoProyecto).Scan(&c.pid); err != nil {
		t.Fatal(err)
	}
	fj := fakejigd.New(t, segundoRepo(nil))
	snap, err := Walk(ctx, fj.Client, segundoProyecto, 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := (&Indexer{DB: c.pool, Jigd: fj.Client}).Ensure(ctx, c.pid, segundoProyecto, snap); err != nil {
		t.Fatal(err)
	}
	if err := SetState(ctx, c.pool, c.pid, State{Tx: 1, Files: len(snap.Files)}); err != nil {
		t.Fatal(err)
	}
	c.files = snap.Files
	SetSecond(mode)
	t.Cleanup(func() { SetSecond("postgres") })
	return c
}

func (c *segundoCaso) search(t *testing.T, fj *fakejigd.Server, files []File, has ...string) Result {
	t.Helper()
	m, err := Compile(Options{Pattern: segundoBuscado})
	if err != nil {
		t.Fatal(err)
	}
	res, err := Search(context.Background(), c.pool, Request{Project: c.pid, Files: files, Matcher: m, Has: has,
		Second: &Second{Jigd: fj.Client, Project: segundoProyecto, Tx: 1, Tree: len(c.files)}})
	if err != nil {
		t.Fatal(err)
	}
	return res
}

// vistos son las rutas y el texto de lo hallado.
func vistos(res Result) string {
	var b strings.Builder
	for _, f := range res.Files {
		for _, block := range f.Found.Blocks {
			for _, l := range block {
				b.WriteString(f.Path + ":" + l.Text + ";")
			}
		}
	}
	return b.String()
}

func delMotor(state string, paths ...string) map[string]any {
	files := []any{}
	for _, p := range paths {
		text := segundoBuscado + " del motor"
		files = append(files, map[string]any{"path": p, "tx": 1, "more": false,
			"lines": []any{map[string]any{"n": 1, "text": text, "spans": [][2]int{{0, len(segundoBuscado)}}, "matches": 1}}})
	}
	return map[string]any{"state": state, "indexed": true, "at": 1, "files": files, "cut": nil, "next": nil}
}

func responde(res any, err *jigd.Error) contesta {
	return func(op string, _ map[string]any) (any, *jigd.Error, bool) {
		if op != "code_search" {
			return nil, nil, false
		}
		return res, err, true
	}
}

func TestSegundoSoloDaLoDeLaLista(t *testing.T) {
	c := nuevoSegundo(t, "engine")
	fj := fakejigd.New(t, segundoRepo(responde(delMotor("ready", "b.txt", "oculto.txt", segundoRuta), nil)))
	var solo []File
	for _, f := range c.files {
		if f.Path == segundoRuta {
			solo = append(solo, f)
		}
	}
	if got, want := vistos(c.search(t, fj, solo)), segundoRuta+":"+segundoBuscado+" del motor;"; got != want {
		t.Errorf("salió %q, se esperaba %q", got, want)
	}
}

func TestSegundoVuelveAPostgres(t *testing.T) {
	c := nuevoSegundo(t, "engine")
	old := "b.txt:" + segundoBuscado + " dos;" + segundoRuta + ":uno " + segundoBuscado + ";"
	at2 := delMotor("ready", "b.txt")
	at2["at"] = 2
	cut := delMotor("ready", "b.txt")
	cut["cut"], cut["indexed"] = "time", false
	for name, answer := range map[string]contesta{
		"building":            responde(delMotor("building"), nil),
		"off":                 responde(delMotor("off"), nil),
		"unsupported":         responde(delMotor("unsupported"), nil),
		"busy":                responde(nil, &jigd.Error{Code: "Busy", Message: "ocupado"}),
		"error":               responde(nil, &jigd.Error{Code: "Internal", Message: "roto"}),
		"otro @N":             responde(at2, nil),
		"a medias sin índice": responde(cut, nil),
		"no la tiene":         nil,
	} {
		t.Run(name, func(t *testing.T) {
			fj := fakejigd.New(t, segundoRepo(answer))
			if got := vistos(c.search(t, fj, c.files)); got != old {
				t.Errorf("salió %q, se esperaba %q", got, old)
			}
			if fj.Calls("code_search") == 0 {
				t.Error("no se llegó a preguntar")
			}
		})
	}
	t.Run("lo que no tiene no se vuelve a preguntar", func(t *testing.T) {
		fj := fakejigd.New(t, segundoRepo(nil))
		c.search(t, fj, c.files)
		c.search(t, fj, c.files)
		if n := fj.Calls("code_search"); n != 1 {
			t.Errorf("preguntó %d veces", n)
		}
	})
}

// Una respuesta a medias se sigue por páginas, y un archivo que llega partido o recortado sale entero.
func TestSegundoSigueHastaLlenar(t *testing.T) {
	c := nuevoSegundo(t, "engine")
	motor := "b.txt:" + segundoBuscado + " del motor;" + segundoRuta + ":" + segundoBuscado + " del motor;"
	index := "b.txt:" + segundoBuscado + " dos;" + segundoRuta + ":uno " + segundoBuscado + ";"
	page := func(cut, next string, paths ...string) map[string]any {
		r := delMotor("ready", paths...)
		if cut != "" {
			r["cut"], r["next"] = cut, next
		}
		return r
	}
	more := func(r map[string]any, i int) map[string]any {
		file := r["files"].([]any)[i].(map[string]any)
		file["more"], file["total"] = true, map[string]any{"lines": 700, "matches": 700}
		return r
	}
	for _, caso := range []struct {
		name  string
		pages map[string]map[string]any // por `after`
		want  string
		calls int
	}{
		{"por archivos", map[string]map[string]any{"": page("files", "b.txt", "b.txt"), "b.txt": page("", "", segundoRuta)}, motor, 2},
		{"página sin nada", map[string]map[string]any{"": page("read", "a"), "a": page("", "", "b.txt", segundoRuta)}, motor, 2},
		{"archivo partido", map[string]map[string]any{
			"":      more(page("lines", segundoRuta, "b.txt", segundoRuta), 1),
			"b.txt": page("", "", segundoRuta),
		}, motor, 2},
		{"más líneas de las que manda", map[string]map[string]any{"": more(page("", "", "b.txt", segundoRuta), 0)}, motor, 1},
		{"sin por dónde seguir", map[string]map[string]any{"": page("time", "", "b.txt")}, "", 1},
		{"fuera de orden", map[string]map[string]any{"": page("", "", segundoRuta, "b.txt")}, index, 1},
	} {
		t.Run(caso.name, func(t *testing.T) {
			fj := fakejigd.New(t, segundoRepo(func(op string, args map[string]any) (any, *jigd.Error, bool) {
				if op != "code_search" {
					return nil, nil, false
				}
				after, _ := args["after"].(string)
				return caso.pages[after], nil, true
			}))
			if got := vistos(c.search(t, fj, c.files)); got != caso.want {
				t.Errorf("salió %q, se esperaba %q", got, caso.want)
			}
			if n := fj.Calls("code_search"); n != caso.calls {
				t.Errorf("preguntó %d veces", n)
			}
		})
	}
}

// Al agotarse el plazo sale lo hallado y dicho que falta; sin índice, mientras exista PostgreSQL, contesta él.
func TestSegundoPlazoAgotado(t *testing.T) {
	c := nuevoSegundo(t, "engine")
	m, err := Compile(Options{Pattern: segundoBuscado})
	if err != nil {
		t.Fatal(err)
	}
	old := "b.txt:" + segundoBuscado + " dos;" + segundoRuta + ":uno " + segundoBuscado + ";"
	for _, caso := range []struct {
		name    string
		indexed bool
		next    any // de la primera página
		want    string
		slow    bool
	}{
		{"a mitad", true, "b.txt", "b.txt:" + segundoBuscado + " del motor;", true},
		{"sin nada", true, nil, "", true},
		{"sin índice", false, "b.txt", old, false},
	} {
		t.Run(caso.name, func(t *testing.T) {
			fj := fakejigd.New(t, segundoRepo(func(op string, args map[string]any) (any, *jigd.Error, bool) {
				if op != "code_search" {
					return nil, nil, false
				}
				if args["after"] != nil {
					time.Sleep(1500 * time.Millisecond)
					return delMotor("ready", segundoRuta), nil, true
				}
				r := delMotor("ready")
				if caso.next != nil {
					r = delMotor("ready", "b.txt")
				}
				r["cut"], r["next"], r["indexed"] = "time", caso.next, caso.indexed
				return r, nil, true
			}))
			res, err := Search(context.Background(), c.pool, Request{Project: c.pid, Files: c.files, Matcher: m, Limit: time.Second,
				Second: &Second{Jigd: fj.Client, Project: segundoProyecto, Tx: 1, Tree: len(c.files)}})
			if err != nil {
				t.Fatal(err)
			}
			if got := vistos(res); got != caso.want || res.Slow != caso.slow || res.Cut != caso.slow {
				t.Errorf("salió %q (a medias: %t y %t), se esperaba %q (%t)", got, res.Cut, res.Slow, caso.want, caso.slow)
			}
		})
	}
}

// Un archivo con más líneas de las que el motor manda cuenta como Find, con lo que el motor dice que hay en todo él.
func TestSegundoArchivoLargoCuentaComoFind(t *testing.T) {
	c := nuevoSegundo(t, "engine")
	m, err := Compile(Options{Pattern: segundoBuscado})
	if err != nil {
		t.Fatal(err)
	}
	content := strings.Repeat(segundoBuscado, 40) + "\n" + strings.Repeat(segundoBuscado+" "+segundoBuscado+"\n", 700)
	want := Find(m, content, 0)
	lines := []any{}
	for i, text := range strings.Split(content, "\n")[:MaxLinesPerFile] {
		var spans [][]int = m.Re.FindAllStringIndex(text, -1)
		lines = append(lines, map[string]any{"n": i + 1, "text": text, "spans": spans, "matches": len(spans)})
	}
	answer := delMotor("ready")
	answer["files"] = []any{map[string]any{"path": "b.txt", "more": true, "lines": lines,
		"total": map[string]any{"lines": want.Matches, "matches": want.Total}}}
	res := c.search(t, fakejigd.New(t, segundoRepo(responde(answer, nil))), c.files)
	if len(res.Files) != 1 || !reflect.DeepEqual(res.Files[0].Found, want) {
		t.Fatalf("no sale como Find")
	}
}

// Con la lista en otro orden que el de ruta (los documentos, por recientes), sale en ese orden.
func TestSegundoRespetaElOrdenDeLaLista(t *testing.T) {
	c := nuevoSegundo(t, "engine")
	fj := fakejigd.New(t, segundoRepo(responde(delMotor("ready", "b.txt", segundoRuta), nil)))
	reversed := slices.Clone(c.files)
	slices.Reverse(reversed)
	want := segundoRuta + ":" + segundoBuscado + " del motor;b.txt:" + segundoBuscado + " del motor;"
	if got := vistos(c.search(t, fj, reversed)); got != want {
		t.Errorf("salió %q, se esperaba %q", got, want)
	}
}

// Los filtros de ruta van como lista de rutas, y contiene: como textos.
func TestSegundoMandaLosFiltros(t *testing.T) {
	c := nuevoSegundo(t, "engine")
	var sent map[string]any
	fj := fakejigd.New(t, segundoRepo(func(op string, args map[string]any) (any, *jigd.Error, bool) {
		if op != "code_search" {
			return nil, nil, false
		}
		sent = args
		return delMotor("ready"), nil, true
	}))
	c.search(t, fj, c.files)
	if sent["paths"] != nil || sent["all"] != nil {
		t.Errorf("sin filtros mandó %v", sent)
	}
	c.search(t, fj, c.files[:1], "uno")
	if got, want := fmt.Sprint(sent["paths"], sent["all"]), "[b.txt] [uno]"; got != want {
		t.Errorf("mandó %s, se esperaba %s", got, want)
	}
}

// Con más rutas de las que caben, lo que un filtro deja al final del árbol no obliga a recorrer lo de delante.
func TestSegundoParteLaListaQueNoCabe(t *testing.T) {
	c := nuevoSegundo(t, "engine")
	files := make([]File, engineMaxPaths+2)
	for i := range files {
		files[i] = File{Path: fmt.Sprintf("z/%05d", i), Hash: c.files[0].Hash}
	}
	first, last := files[1].Path, files[len(files)-1].Path
	var asked []int
	fj := fakejigd.New(t, segundoRepo(func(op string, args map[string]any) (any, *jigd.Error, bool) {
		if op != "code_search" {
			return nil, nil, false
		}
		paths, _ := args["paths"].([]any)
		asked = append(asked, len(paths))
		switch len(paths) {
		case 0:
			r := delMotor("ready", "a")
			r["cut"], r["next"] = "files", "a"
			return r, nil, true
		case engineMaxPaths:
			return delMotor("ready", first), nil, true
		}
		return delMotor("ready", last), nil, true
	}))
	m, err := Compile(Options{Pattern: segundoBuscado})
	if err != nil {
		t.Fatal(err)
	}
	res, err := Search(context.Background(), c.pool, Request{Project: c.pid, Files: files, Matcher: m,
		Second: &Second{Jigd: fj.Client, Project: segundoProyecto, Tx: 1, Tree: len(files) + 1}})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := vistos(res), first+":"+segundoBuscado+" del motor;"+last+":"+segundoBuscado+" del motor;"; got != want {
		t.Errorf("salió %q, se esperaba %q", got, want)
	}
	if got, want := fmt.Sprint(asked), fmt.Sprint([]int{0, engineMaxPaths, 2}); got != want {
		t.Errorf("mandó %s rutas, se esperaba %s", got, want)
	}
}

func TestSegundoNoSePreguntaSinPermiso(t *testing.T) {
	c := nuevoSegundo(t, "engine")
	ctx := context.Background()
	fj := fakejigd.New(t, segundoRepo(responde(delMotor("ready", segundoRuta), nil)))
	q := store.New(c.pool)
	search := func() Across {
		t.Helper()
		res, err := Everywhere(ctx, authz.New(q), q, c.pool, fj.Client, authz.Actor{}, AcrossQuery{Raw: segundoBuscado + " proyecto:" + c.org + "/jig"})
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	if res := search(); len(res.Hits) != 0 || fj.Calls("code_search") != 0 {
		t.Fatalf("sin permiso: %d proyectos con resultados y %d preguntas", len(res.Hits), fj.Calls("code_search"))
	}
	if _, err := c.pool.Exec(ctx, `UPDATE projects SET visibility = 'public' WHERE id = $1`, c.pid); err != nil {
		t.Fatal(err)
	}
	if res := search(); len(res.Hits) != 1 || fj.Calls("code_search") != 1 {
		t.Fatalf("con permiso: %d proyectos con resultados y %d preguntas", len(res.Hits), fj.Calls("code_search"))
	}
}

// comparisons es cuántas comparaciones van con ese resultado y esa causa.
func comparisons(t *testing.T, result, cause string) int {
	t.Helper()
	var b bytes.Buffer
	compareResults.WriteMetrics(&b)
	m := regexp.MustCompile(`result="` + result + `",cause="` + cause + `"\} (\d+)`).FindStringSubmatch(b.String())
	if m == nil {
		return 0
	}
	n, err := strconv.Atoi(m[1])
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// compared espera a que acabe la comparación en curso.
func compared() {
	comparing <- struct{}{}
	<-comparing
}

func TestSegundoCompararNoCambiaNiFiltra(t *testing.T) {
	c := nuevoSegundo(t, "compare")
	var log bytes.Buffer
	before := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&log, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(before) })
	old := "b.txt:" + segundoBuscado + " dos;" + segundoRuta + ":uno " + segundoBuscado + ";"

	release := make(chan struct{})
	slow := fakejigd.New(t, segundoRepo(func(op string, _ map[string]any) (any, *jigd.Error, bool) {
		if op != "code_search" {
			return nil, nil, false
		}
		<-release
		return delMotor("ready", "oculto.txt", segundoRuta), nil, true
	}))
	missing, extra, queued := comparisons(t, "falta", ""), comparisons(t, "sobra", ""), comparisons(t, "no_comparable", "cola")
	// El segundo aún no ha contestado: la respuesta no lo espera, y la siguiente comparación se descarta.
	for range 2 {
		if got := vistos(c.search(t, slow, c.files)); got != old {
			t.Errorf("salió %q, se esperaba %q", got, old)
		}
	}
	close(release)
	compared()
	if n := comparisons(t, "falta", "") - missing; n != 1 {
		t.Errorf("falta: %d", n)
	}
	// oculto.txt no está en la lista: no cuenta como de más.
	if n := comparisons(t, "sobra", "") - extra; n != 0 {
		t.Errorf("sobra: %d", n)
	}
	if n := comparisons(t, "no_comparable", "cola") - queued; n != 1 {
		t.Errorf("descartadas por cola: %d", n)
	}

	broken := fakejigd.New(t, segundoRepo(responde(nil, &jigd.Error{Code: "Internal", Message: segundoBuscado + " " + segundoRuta + " " + segundoProyecto})))
	failed := comparisons(t, "error", "")
	c.search(t, broken, c.files)
	compared()
	if n := comparisons(t, "error", "") - failed; n != 1 {
		t.Errorf("errores: %d", n)
	}

	var metrics bytes.Buffer
	obs.Default.Write(&metrics, "prueba", nil)
	if !strings.Contains(metrics.String(), "jighub_code_search_compare_total") {
		t.Fatal("la métrica no está registrada")
	}
	for _, secret := range []string{segundoBuscado, segundoRuta, segundoProyecto} {
		if strings.Contains(log.String(), secret) || strings.Contains(metrics.String(), secret) {
			t.Errorf("%q salió en los registros o en las métricas", secret)
		}
	}
}
