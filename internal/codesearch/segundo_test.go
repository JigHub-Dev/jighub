package codesearch

import (
	"bytes"
	"context"
	"log/slog"
	"regexp"
	"strconv"
	"strings"
	"testing"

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

func (c *segundoCaso) search(t *testing.T, fj *fakejigd.Server, files []File) Result {
	t.Helper()
	m, err := Compile(Options{Pattern: segundoBuscado})
	if err != nil {
		t.Fatal(err)
	}
	res, err := Search(context.Background(), c.pool, Request{Project: c.pid, Files: files, Matcher: m,
		Second: &Second{Jigd: fj.Client, Project: segundoProyecto, Tx: 1}})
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
			"lines": []any{map[string]any{"n": 1, "text": text, "spans": [][2]int{{0, len(segundoBuscado)}}}}})
	}
	return map[string]any{"state": state, "at": 1, "files": files, "cut": nil, "next": nil}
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
	cut["cut"] = "time"
	for name, answer := range map[string]contesta{
		"building":    responde(delMotor("building"), nil),
		"off":         responde(delMotor("off"), nil),
		"unsupported": responde(delMotor("unsupported"), nil),
		"busy":        responde(nil, &jigd.Error{Code: "Busy", Message: "ocupado"}),
		"error":       responde(nil, &jigd.Error{Code: "Internal", Message: "roto"}),
		"otro @N":     responde(at2, nil),
		"a medias":    responde(cut, nil),
		"no la tiene": nil,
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
		return delMotor("ready", segundoRuta, "oculto.txt"), nil, true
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
