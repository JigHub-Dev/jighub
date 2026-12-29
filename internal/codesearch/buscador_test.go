package codesearch

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/authz"
	"jighub/internal/codesearch/fakejigd"
	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/store"
)

const (
	motorBuscado  = "agujaunica"
	motorRuta     = "rutaunica.txt"
	motorProyecto = "proyectounico"
)

type contesta = func(op string, args map[string]any) (any, *jigd.Error, bool)

func motorRepo(answer contesta) fakejigd.Repo {
	return fakejigd.Repo{Project: motorProyecto, Answer: answer, Versions: []fakejigd.Version{{Agent: "ana", Files: map[string]string{
		motorRuta: "uno " + motorBuscado + "\n",
		"b.txt":   motorBuscado + " dos\n",
	}}}}
}

// motorArchivos es la lista de archivos del proyecto de juguete.
func motorArchivos(t *testing.T, fj *fakejigd.Server) []File {
	t.Helper()
	snap, err := Walk(context.Background(), fj.Client, motorProyecto, 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	return snap.Files
}

func motorBusqueda(t *testing.T, fj *fakejigd.Server, files []File, tree int, has ...string) (Result, error) {
	t.Helper()
	m, err := Compile(Options{Pattern: motorBuscado})
	if err != nil {
		t.Fatal(err)
	}
	return Search(context.Background(), Request{Files: files, Matcher: m, Has: has, Engine: EngineFor(fj.Client, motorProyecto, 1, "", tree)})
}

type motorCaso struct{ files []File }

func nuevoMotor(t *testing.T) *motorCaso {
	t.Helper()
	return &motorCaso{files: motorArchivos(t, fakejigd.New(t, motorRepo(nil)))}
}

func (c *motorCaso) search(t *testing.T, fj *fakejigd.Server, files []File, has ...string) Result {
	t.Helper()
	res, err := motorBusqueda(t, fj, files, len(c.files), has...)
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
		text := motorBuscado + " del motor"
		files = append(files, map[string]any{"path": p, "tx": 1, "more": false,
			"lines": []any{map[string]any{"n": 1, "text": text, "spans": [][2]int{{0, len(motorBuscado)}}, "matches": 1}}})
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

func TestMotorSoloDaLoDeLaLista(t *testing.T) {
	c := nuevoMotor(t)
	fj := fakejigd.New(t, motorRepo(responde(delMotor("ready", "b.txt", "oculto.txt", motorRuta), nil)))
	var solo []File
	for _, f := range c.files {
		if f.Path == motorRuta {
			solo = append(solo, f)
		}
	}
	if got, want := vistos(c.search(t, fj, solo)), motorRuta+":"+motorBuscado+" del motor;"; got != want {
		t.Errorf("salió %q, se esperaba %q", got, want)
	}
}

// Un buscador que no contesta bien es un error, nunca «sin resultados».
func TestMotorQueFallaEsError(t *testing.T) {
	c := nuevoMotor(t)
	at2 := delMotor("ready", "b.txt")
	at2["at"] = 2
	for name, caso := range map[string]struct {
		answer contesta
		want   error
	}{
		"building":       {responde(delMotor("building"), nil), ErrSearch},
		"off":            {responde(delMotor("off"), nil), ErrSearch},
		"unsupported":    {responde(delMotor("unsupported"), nil), ErrSearch},
		"busy":           {responde(nil, &jigd.Error{Code: "Busy", Message: "ocupado"}), ErrBusy},
		"error":          {responde(nil, &jigd.Error{Code: "Internal", Message: "roto"}), ErrSearch},
		"otro @N":        {responde(at2, nil), ErrSearch},
		"fuera de orden": {responde(delMotor("ready", motorRuta, "b.txt"), nil), ErrSearch},
	} {
		t.Run(name, func(t *testing.T) {
			res, err := motorBusqueda(t, fakejigd.New(t, motorRepo(caso.answer)), c.files, len(c.files))
			if !errors.Is(err, caso.want) || len(res.Files) != 0 {
				t.Errorf("salió %q y %v, se esperaba %v", vistos(res), err, caso.want)
			}
		})
	}
}

// Una respuesta a medias se sigue por páginas, y un archivo que llega partido o recortado sale entero.
func TestMotorSigueHastaLlenar(t *testing.T) {
	c := nuevoMotor(t)
	motor := "b.txt:" + motorBuscado + " del motor;" + motorRuta + ":" + motorBuscado + " del motor;"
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
		{"por archivos", map[string]map[string]any{"": page("files", "b.txt", "b.txt"), "b.txt": page("", "", motorRuta)}, motor, 2},
		{"página sin nada", map[string]map[string]any{"": page("read", "a"), "a": page("", "", "b.txt", motorRuta)}, motor, 2},
		{"archivo partido", map[string]map[string]any{
			"":      more(page("lines", motorRuta, "b.txt", motorRuta), 1),
			"b.txt": page("", "", motorRuta),
		}, motor, 2},
		{"más líneas de las que manda", map[string]map[string]any{"": more(page("", "", "b.txt", motorRuta), 0)}, motor, 1},
		{"sin por dónde seguir", map[string]map[string]any{"": page("time", "", "b.txt")}, "", 1},
	} {
		t.Run(caso.name, func(t *testing.T) {
			fj := fakejigd.New(t, motorRepo(func(op string, args map[string]any) (any, *jigd.Error, bool) {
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

// Al agotarse el plazo sale lo hallado y dicho que falta, también sin índice.
func TestMotorPlazoAgotado(t *testing.T) {
	c := nuevoMotor(t)
	m, err := Compile(Options{Pattern: motorBuscado})
	if err != nil {
		t.Fatal(err)
	}
	for _, caso := range []struct {
		name    string
		indexed bool
		next    any // de la primera página
		want    string
	}{
		{"a mitad", true, "b.txt", "b.txt:" + motorBuscado + " del motor;"},
		{"sin nada", true, nil, ""},
		{"sin índice", false, "b.txt", "b.txt:" + motorBuscado + " del motor;"},
	} {
		t.Run(caso.name, func(t *testing.T) {
			fj := fakejigd.New(t, motorRepo(func(op string, args map[string]any) (any, *jigd.Error, bool) {
				if op != "code_search" {
					return nil, nil, false
				}
				if args["after"] != nil {
					time.Sleep(1500 * time.Millisecond)
					return delMotor("ready", motorRuta), nil, true
				}
				r := delMotor("ready")
				if caso.next != nil {
					r = delMotor("ready", "b.txt")
				}
				r["cut"], r["next"], r["indexed"] = "time", caso.next, caso.indexed
				return r, nil, true
			}))
			res, err := Search(context.Background(), Request{Files: c.files, Matcher: m, Limit: time.Second,
				Engine: EngineFor(fj.Client, motorProyecto, 1, "", len(c.files))})
			if err != nil {
				t.Fatal(err)
			}
			if got := vistos(res); got != caso.want || !res.Slow || !res.Cut {
				t.Errorf("salió %q (a medias: %t y %t), se esperaba %q", got, res.Cut, res.Slow, caso.want)
			}
		})
	}
}

// Un archivo con más líneas de las que el motor manda cuenta lo que el motor dice que hay en todo él.
func TestMotorArchivoLargo(t *testing.T) {
	c := nuevoMotor(t)
	lines := []any{}
	for i := range MaxLinesPerFile {
		lines = append(lines, map[string]any{"n": i + 1, "text": motorBuscado, "spans": [][2]int{{0, len(motorBuscado)}}, "matches": 1})
	}
	answer := delMotor("ready")
	answer["files"] = []any{map[string]any{"path": "b.txt", "more": true, "lines": lines, "total": map[string]any{"lines": 700, "matches": 1400}}}
	res := c.search(t, fakejigd.New(t, motorRepo(responde(answer, nil))), c.files)
	if len(res.Files) != 1 {
		t.Fatalf("salieron %d archivos", len(res.Files))
	}
	if f := res.Files[0].Found; !f.Capped || f.Matches != 700 || f.Total != 1400 || len(f.Blocks) != 1 || len(f.Blocks[0]) != MaxLinesPerFile {
		t.Fatalf("Capped=%t Matches=%d Total=%d bloques=%d", f.Capped, f.Matches, f.Total, len(f.Blocks))
	}
}

// Con la lista en otro orden que el de ruta (los documentos, por recientes), sale en ese orden.
func TestMotorRespetaElOrdenDeLaLista(t *testing.T) {
	c := nuevoMotor(t)
	fj := fakejigd.New(t, motorRepo(responde(delMotor("ready", "b.txt", motorRuta), nil)))
	reversed := slices.Clone(c.files)
	slices.Reverse(reversed)
	want := motorRuta + ":" + motorBuscado + " del motor;b.txt:" + motorBuscado + " del motor;"
	if got := vistos(c.search(t, fj, reversed)); got != want {
		t.Errorf("salió %q, se esperaba %q", got, want)
	}
}

// Los filtros de ruta van como lista de rutas, y contiene: como textos.
func TestMotorMandaLosFiltros(t *testing.T) {
	c := nuevoMotor(t)
	var sent map[string]any
	fj := fakejigd.New(t, motorRepo(func(op string, args map[string]any) (any, *jigd.Error, bool) {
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
func TestMotorParteLaListaQueNoCabe(t *testing.T) {
	c := nuevoMotor(t)
	files := make([]File, engineMaxPaths+2)
	for i := range files {
		files[i] = File{Path: fmt.Sprintf("z/%05d", i), Hash: c.files[0].Hash}
	}
	first, last := files[1].Path, files[len(files)-1].Path
	var asked []int
	fj := fakejigd.New(t, motorRepo(func(op string, args map[string]any) (any, *jigd.Error, bool) {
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
	m, err := Compile(Options{Pattern: motorBuscado})
	if err != nil {
		t.Fatal(err)
	}
	res, err := Search(context.Background(), Request{Files: files, Matcher: m,
		Engine: EngineFor(fj.Client, motorProyecto, 1, "", len(files)+1)})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := vistos(res), first+":"+motorBuscado+" del motor;"+last+":"+motorBuscado+" del motor;"; got != want {
		t.Errorf("salió %q, se esperaba %q", got, want)
	}
	if got, want := fmt.Sprint(asked), fmt.Sprint([]int{0, engineMaxPaths, 2}); got != want {
		t.Errorf("mandó %s rutas, se esperaba %s", got, want)
	}
}

func TestMotorNoSePreguntaSinPermiso(t *testing.T) {
	ctx := context.Background()
	var pool *pgxpool.Pool = dbtest.Pool(t)
	slug := "o" + uuid.NewString()[:8]
	var org, pid uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO organizations (slug, name, private) VALUES ($1, 'Equipo', false) RETURNING id`, slug).Scan(&org); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO projects (org_id, slug, name, jigd_project) VALUES ($1, 'jig', 'jig', $2) RETURNING id`, org, motorProyecto).Scan(&pid); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO trunk_index_state (project_id, indexed_tip) VALUES ($1, 1)`, pid); err != nil {
		t.Fatal(err)
	}
	fj := fakejigd.New(t, motorRepo(nil))
	q := store.New(pool)
	search := func() Across {
		t.Helper()
		res, err := Everywhere(ctx, authz.New(q), q, pool, fj.Client, authz.Actor{}, AcrossQuery{Raw: motorBuscado + " proyecto:" + slug + "/jig"})
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	if res := search(); len(res.Hits) != 0 || fj.Calls("code_search") != 0 {
		t.Fatalf("sin permiso: %d proyectos con resultados y %d preguntas", len(res.Hits), fj.Calls("code_search"))
	}
	if _, err := pool.Exec(ctx, `UPDATE projects SET visibility = 'public' WHERE id = $1`, pid); err != nil {
		t.Fatal(err)
	}
	if res := search(); len(res.Hits) != 1 || fj.Calls("code_search") != 1 {
		t.Fatalf("con permiso: %d proyectos con resultados y %d preguntas", len(res.Hits), fj.Calls("code_search"))
	}
}

// La preselección de «reemplazar» solo quita lo que el buscador miró y no lleva el texto; con cualquier duda, no quita nada.
func TestMayHoldNuncaSeSaltaUnArchivo(t *testing.T) {
	repo := func(answer contesta) fakejigd.Repo {
		return fakejigd.Repo{Project: motorProyecto, Answer: answer, Versions: []fakejigd.Version{{Agent: "ana", Files: map[string]string{
			"con.txt":     "hay " + motorBuscado + "\n",
			"sin.txt":     "nada\n",
			"grande.txt":  strings.Repeat("relleno\n", 1<<18) + motorBuscado + "\n",
			"larga.txt":   strings.Repeat("x", 30_000) + motorBuscado + "\n",
			"binario.bin": "\x00" + motorBuscado,
		}}}}
	}
	files := motorArchivos(t, fakejigd.New(t, repo(nil)))
	m, err := Compile(Options{Pattern: motorBuscado, CaseSensitive: true})
	if err != nil {
		t.Fatal(err)
	}
	names := func(answer contesta) string {
		fj := fakejigd.New(t, repo(answer))
		var out []string
		for _, f := range MayHold(context.Background(), EngineFor(fj.Client, motorProyecto, 1, "", len(files)), files, m) {
			out = append(out, f.Path)
		}
		slices.Sort(out)
		return fmt.Sprint(out)
	}
	if got, want := names(nil), "[binario.bin con.txt grande.txt larga.txt]"; got != want {
		t.Errorf("salió %s, se esperaba %s", got, want)
	}
	all := "[binario.bin con.txt grande.txt larga.txt sin.txt]"
	cut := delMotor("ready")
	cut["cut"] = "time"
	for name, answer := range map[string]contesta{
		"error":               responde(nil, &jigd.Error{Code: "Internal", Message: "roto"}),
		"a medias sin seguir": responde(cut, nil),
		"construyendo":        responde(delMotor("building"), nil),
	} {
		if got := names(answer); got != all {
			t.Errorf("%s: salió %s, se esperaba %s", name, got, all)
		}
	}
}
