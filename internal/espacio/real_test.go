package espacio_test

// El tope contra un jigd de verdad (JIGHUB_E2E_JIGD, jig @165 o posterior). Con uno que no sabe `usage`, o sin binario, se salta.

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"jighub/internal/espacio"
	"jighub/internal/filtro"
	"jighub/internal/jigd"
	"jighub/internal/jigdtest"
	"jighub/internal/store"
)

type real struct {
	*env
	s  *jigdtest.Server
	jd *jigd.Client
}

func newReal(t *testing.T, capMB int64, opts ...jigdtest.Option) *real {
	t.Helper()
	s := jigdtest.Start(t, opts...)
	jd := jigd.New(s.Socket)
	s.Import("sonda", map[string]string{"a.txt": "a\n"})
	var je *jigd.Error
	if _, err := jd.Usage(context.Background(), "sonda"); errors.As(err, &je) && je.Code == jigd.CodeOutdated {
		t.Skip("este jigd no sabe `usage`")
	} else if err != nil {
		t.Fatal(err)
	}
	return &real{env: newEnvWith(t, capMB, jd), s: s, jd: jd}
}

// repo crea el proyecto en jighub y en jig.
func (r *real) repo(o store.Organization, slug string) string {
	r.t.Helper()
	p := r.project(o, slug)
	r.s.Import(p.JigdProject, map[string]string{"README.md": "# " + slug + "\n"})
	return p.JigdProject
}

// noise son n bytes que no comprimen y que no parecen un binario compilado.
func noise(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return "datos\n" + string(b)
}

// folder es la carpeta de trabajo de un agente (jighub no abre carpetas: escribe con `land` y los archivos en la petición).
type folder struct {
	Folder string `json:"folder"`
	Path   string `json:"path"`
}

// agent manda una operación por el socket como la CLI de un agente; el error de jig vuelve como el que vería jighub.
func (r *real) agent(op string, args map[string]any, out any) error {
	raw, err := r.s.Request(op, args)
	if err != nil {
		if _, body, ok := strings.Cut(err.Error(), "jigd "+op+": "); ok {
			je := &jigd.Error{}
			if json.Unmarshal([]byte(body), je) == nil && je.Code != "" {
				return je
			}
		}
		return err
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(raw, out)
}

func (r *real) open(project, task string) (folder, error) {
	var f folder
	err := r.agent("start", map[string]any{"project": project, "task": task, "agent": task}, &f)
	return f, err
}

func (r *real) landFolder(f folder, task string) (jigd.Landed, error) {
	var out jigd.Landed
	err := r.agent("land", map[string]any{"folder": f.Folder, "agent": task, "motive": task}, &out)
	return out, err
}

func (r *real) release_(f folder, task string) error {
	return r.agent("release", map[string]any{"folder": f.Folder, "agent": task}, nil)
}

// land hace lo que un agente: carpeta, archivos, `land` y `release`. El error es el que dio `land`.
func (r *real) land(project, task string, files map[string]string) (jigd.Landed, error) {
	f, err := r.open(project, task)
	if err != nil {
		return jigd.Landed{}, err
	}
	jigdtest.Write(r.t, f.Path, files)
	out, err := r.landFolder(f, task)
	if err != nil { // como un agente que se rinde: quita lo que escribió para poder soltar la carpeta
		for rel := range files {
			_ = os.Remove(filepath.Join(f.Path, filepath.FromSlash(rel)))
		}
	}
	_ = r.release_(f, task)
	return out, err
}

// send hace lo que jighub (editor web, unir): `land` con los archivos en la petición, sobre la punta.
func (r *real) send(project, motive string, files ...jigd.LandFile) (jigd.Landed, error) {
	ctx := context.Background()
	last, err := r.jd.Log(ctx, project, 0, 0, 1)
	if err != nil {
		return jigd.Landed{}, err
	}
	return r.jd.Land(ctx, jigd.LandInput{Project: project, Base: last.Tip, Files: files, Motive: motive, Task: motive, Agent: "web"})
}

func file(path, content string) jigd.LandFile {
	return jigd.LandFile{Path: path, Content: []byte(content)}
}

func (r *real) usage(project string) jigd.ProjectUsage {
	r.t.Helper()
	u, err := r.jd.Usage(context.Background(), project)
	if err != nil {
		r.t.Fatal(err)
	}
	return u
}

// total es lo que cuenta contra el tope y lo que los topes puestos en jig dejan llegar a ocupar.
func (r *real) total(projects ...string) (used, possible int64) {
	r.t.Helper()
	for _, p := range projects {
		u := r.usage(p)
		used += u.Billable()
		possible += max(u.Quota(), u.Billable())
	}
	return used, possible
}

func refusal(t *testing.T, err error) string {
	t.Helper()
	msg, ok := filtro.Refusal(err)
	if !ok {
		var je *jigd.Error
		if errors.As(err, &je) {
			t.Fatalf("jig contestó algo que no se traduce: %s %s %s", je.Code, je.Message, je.Details)
		}
		t.Fatalf("quería un rechazo, dio %v", err)
	}
	return msg
}

// La subida directa de jighub contra jig: cabe el 90 % del hueco aunque haya otro proyecto y un reparto en medio; el 101 % no.
func TestRealSubidaDeCasiTodoElHueco(t *testing.T) {
	const limit = 40 * mb
	r := newReal(t, 40)
	ana := r.person("ana")
	org := r.org("ana", "gratis", ana)
	owner := espacio.Person(ana.ID)
	a, b := r.repo(org, "a"), r.repo(org, "b")
	r.balance(owner)
	p, err := r.q.GetProject(context.Background(), store.GetProjectParams{OrgID: org.ID, Slug: "a"})
	if err != nil {
		t.Fatal(err)
	}
	used, _ := r.total(a, b)
	free := limit - used

	ctx := context.Background()
	if _, err := r.svc.HoldLand(ctx, org.ID, p.ID, free*101/100); !sinSitio(err) {
		t.Fatalf("el 101 %% no cabe: %v", err)
	}
	var files []jigd.LandFile
	var size int64
	for i := range 5 {
		sp, err := jigd.Spool(t.TempDir(), strings.NewReader(noise(int(free*90/100/5)-6)), limit)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, jigd.LandFile{Path: "datos" + strconv.Itoa(i) + ".dat", Source: sp})
		size += sp.Size
	}
	done, err := r.svc.HoldLand(ctx, org.ID, p.ID, size)
	if err != nil {
		t.Fatalf("el 90 %% cabe: %v", err)
	}
	r.balance(owner)
	if _, err := r.send(a, "subida", files...); err != nil {
		t.Fatalf("jig no dejó entrar %d de %d libres: %v (%+v)", size, free, err, r.usage(a))
	}
	done(true)
	r.balance(owner)
	if used, possible := r.total(a, b); used > limit || possible > limit || used < size {
		t.Fatalf("ocupan %d, pueden llegar a %d, tope %d", used, possible, int64(limit))
	}
}

// Usage y project_quota de verdad; un land que se pasa no entra ni se guarda; liberar espacio deja volver a entrar.
func TestRealTopeYLiberar(t *testing.T) {
	const limit = 8 * mb
	r := newReal(t, 8)
	ana := r.person("ana")
	org := r.org("ana", "gratis", ana)
	owner := espacio.Person(ana.ID)
	a := r.repo(org, "a")

	u := r.usage(a)
	if u.Bytes <= 0 || u.Changes != 1 || u.QuotaBytes != nil {
		t.Fatalf("usage de un proyecto nuevo: %+v", u)
	}
	r.balance(owner)
	if q := r.usage(a).Quota(); q <= u.Billable() || q > limit {
		t.Fatalf("tope puesto en jig: %d", q)
	}

	// Un solo land que se pasa (el tope del dueño es 8 MB; trae 9 MB en dos archivos por debajo del máximo por archivo).
	before := r.usage(a)
	_, err := r.land(a, "grande", map[string]string{"uno.dat": noise(9 * mb / 2), "dos.dat": noise(9 * mb / 2)})
	if msg := refusal(t, err); !strings.Contains(msg, "no queda espacio") {
		t.Fatalf("mensaje: %s", msg)
	}
	after := r.usage(a)
	if after.Changes != before.Changes {
		t.Fatalf("el land que se pasa entró: @%d", after.Changes)
	}
	if after.Billable() > limit {
		t.Fatalf("el rechazo dejó %d bytes, más que el tope", after.Billable())
	}
	t.Logf("tras el rechazo: antes %d bytes, después %d (lo que cabía de la carpeta rechazada sigue guardado)", before.Billable(), after.Billable())

	// Con adjuntos ocupando el resto, ni un cambio pequeño entra; al quitarlos vuelve a entrar.
	rel := r.release(r.project(org, "solo-adjuntos"))
	r.s.Import("ana-solo-adjuntos", map[string]string{"x": "x\n"})
	free := limit - r.balance(owner).Used()
	if err := r.attach(org, rel, free-64<<10); err != nil {
		t.Fatalf("el adjunto cabe: %v", err)
	}
	r.balance(owner)
	_, err = r.land(a, "lleno", map[string]string{"tres.dat": noise(mb)})
	refusal(t, err)
	wantFull(t, r.attach(org, rel, mb))
	if used, possible := r.total(a, "ana-solo-adjuntos"); used+free-64<<10 > limit || possible+free-64<<10 > limit {
		t.Fatalf("pasa del tope: ocupa %d, podría %d", used, possible)
	}
	r.exec("DELETE FROM release_attachments")
	r.balance(owner)
	if _, err := r.land(a, "despues", map[string]string{"cuatro.dat": noise(mb / 2)}); err != nil {
		t.Fatalf("liberado el espacio debe entrar: %v", err)
	}

	// Sin tope en la instalación, jighub quita los que puso.
	r.qs.StorageBaseMB = 0
	r.balance(owner)
	if got := r.usage(a); got.QuotaBytes != nil {
		t.Fatalf("el tope sigue puesto: %d", *got.QuotaBytes)
	}
}

// Dos proyectos subiendo a la vez, con repartos en medio, hasta llenarse: la suma nunca pasa del tope.
func TestRealDosProyectosALaVez(t *testing.T) {
	const limit = 12 * mb
	r := newReal(t, 12)
	ana := r.person("ana")
	org := r.org("ana", "gratis", ana)
	owner := espacio.Person(ana.ID)
	a, b := r.repo(org, "a"), r.repo(org, "b")
	r.balance(owner)

	var wg sync.WaitGroup
	entered := map[string]int{}
	var mu sync.Mutex
	for _, p := range []string{a, b} { // a como un agente, b como jighub
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range 30 {
				name := "f" + strings.Repeat("x", i) + ".dat"
				var err error
				if p == a {
					_, err = r.land(p, "carga", map[string]string{name: noise(mb * 3 / 4)})
				} else {
					_, err = r.send(p, "carga", file(name, noise(mb*3/4)))
				}
				if err != nil {
					if _, ok := filtro.Refusal(err); !ok {
						t.Errorf("%s: %v", p, err)
					}
				} else {
					mu.Lock()
					entered[p]++
					mu.Unlock()
				}
				if i%3 == 2 {
					if _, err := r.svc.Balance(context.Background(), owner, 0, nil); err != nil {
						t.Errorf("reparto: %v", err)
					}
				}
				if used, _ := r.total(a, b); used > limit {
					t.Errorf("la suma pasó del tope: %d de %d", used, int64(limit))
					return
				}
			}
		}()
	}
	wg.Wait()
	r.balance(owner)
	used, possible := r.total(a, b)
	t.Logf("entraron a=%d b=%d; ocupan %d de %d; con los topes pueden llegar a %d", entered[a], entered[b], used, int64(limit), possible)
	if used > limit || possible > limit || used < limit/2 {
		t.Fatalf("ocupan %d, pueden llegar a %d, tope %d", used, possible, int64(limit))
	}

	// Borrar un proyecto libera su parte para el otro.
	r.exec("DELETE FROM projects WHERE jigd_project = $1", b)
	r.balance(owner)
	if _, err := r.land(a, "tras-borrar", map[string]string{"z.dat": noise(mb)}); err != nil {
		t.Fatalf("borrado el otro proyecto debe entrar: %v", err)
	}
}

// El filtro de land de verdad: cada rechazo y cada aviso se traducen.
func TestRealFiltro(t *testing.T) {
	r := newReal(t, 512)
	r.s.Import("f", map[string]string{"README.md": "x\n"})
	for name, c := range map[string]struct {
		files map[string]string
		want  []string
	}{
		"node_modules": {map[string]string{"web/node_modules/a.js": "x\n"}, []string{"web/node_modules/a.js", "node_modules/", "[land] allow"}},
		"binario":      {map[string]string{"bin/app": "\x7fELF\x02\x01\x01\x00" + strings.Repeat("\x00", 200)}, []string{"binario compilado (ELF)"}},
		"grande":       {map[string]string{"video.dat": noise(11 * mb)}, []string{"ocupa 11 MB y el máximo por archivo es 10 MB"}},
	} {
		before := r.usage("f")
		_, err := r.land("f", name, c.files)
		msg := refusal(t, err)
		for _, want := range c.want {
			if !strings.Contains(msg, want) {
				t.Errorf("%s: falta %q en %q", name, want, msg)
			}
		}
		t.Logf("%s: %s", name, msg)
		t.Logf("%s: lo rechazado ocupa %d bytes en el proyecto", name, r.usage("f").Billable()-before.Billable())
	}

	landed, err := r.land("f", "dudoso", map[string]string{"dist/a.js": "x\n"})
	if err != nil {
		t.Fatal(err)
	}
	if w := filtro.Warnings(landed.Warnings); len(w) != 1 || !strings.Contains(w[0], "dist/a.js") || !strings.Contains(w[0], ".jigignore") {
		t.Errorf("avisos del land: %q (%s)", w, landed.Warnings)
	}
	show, err := r.jd.Show(context.Background(), "f", landed.Tx)
	if err != nil {
		t.Fatal(err)
	}
	if w := filtro.Warnings(show.ServerSaw.Warnings); len(w) != 1 || !strings.Contains(w[0], "dist/a.js") {
		t.Errorf("avisos en la ficha: %q (%s)", w, show.ServerSaw.Warnings)
	}
}

// En el tope no entra nada nuevo, pero borrar sí; la carpeta de un agente se suelta aunque su borrador no quepa, sin guardarlo (A20).
func TestRealEnElTope(t *testing.T) {
	r := newReal(t, 8)
	ana := r.person("ana")
	org := r.org("ana", "gratis", ana)
	owner := espacio.Person(ana.ID)
	a := r.repo(org, "a")
	r.balance(owner)
	if _, err := r.land(a, "casi-todo", map[string]string{"grande.dat": noise(7 * mb)}); err != nil {
		t.Fatal(err)
	}
	r.balance(owner)

	ctx := context.Background()
	full, err := r.open(a, "lleno")
	if err != nil {
		t.Fatal(err)
	}
	jigdtest.Write(t, full.Path, map[string]string{"otro.dat": noise(2 * mb), "README.md": "cambiado\n"})
	_, err = r.landFolder(full, "lleno")
	refusal(t, err)
	before := r.usage(a).Billable()
	var freed struct {
		DraftSaved *bool `json:"draft_saved"`
	}
	if err := r.agent("release", map[string]any{"folder": full.Folder, "agent": "lleno"}, &freed); err != nil {
		t.Fatalf("en el tope la carpeta de un agente se debe poder soltar: %v", err)
	}
	if freed.DraftSaved == nil || *freed.DraftSaved {
		t.Errorf("jig debe decir que no guardó el borrador que no cabe (draft_saved=%v)", freed.DraftSaved)
	}
	if after := r.usage(a).Billable(); after > before {
		t.Errorf("soltar ocupó más: de %d a %d bytes", before, after)
	}

	// Lo que hace el editor web: en el tope lo nuevo no entra y un borrado sí.
	_, err = r.send(a, "nuevo", file("mas.dat", noise(2*mb)))
	refusal(t, err)
	if _, err := r.send(a, "borrar", jigd.LandFile{Path: "grande.dat", Delete: true}); err != nil {
		t.Fatalf("en el tope un borrado debe entrar: %v", err)
	}
	if _, err := r.jd.Cat(ctx, a, 1, "README.md"); err != nil {
		t.Fatalf("en el tope se puede leer: %v", err)
	}
	if u := r.usage(a); u.Billable() < 7*mb {
		t.Fatalf("borrar del árbol liberó sitio (%+v): cambiar el aviso, que dice que no", u)
	}
	if _, err := r.jd.ProjectDelete(ctx, a, a, "ana"); err != nil {
		t.Fatalf("en el tope se puede borrar el proyecto: %v", err)
	}
}

// Con la instalación llena y al dueño de sobra: lo nuevo no entra por jig y un borrado sí; se lee y el proyecto se puede borrar.
func TestRealEnElTopeDeLaInstalacion(t *testing.T) {
	r := newReal(t, 512)
	ana := r.person("ana")
	org := r.org("ana", "gratis", ana)
	a := r.repo(org, "a")
	if _, err := r.land(a, "casi-todo", map[string]string{"grande.dat": noise(7 * mb)}); err != nil {
		t.Fatal(err)
	}
	r.svc.Total = 4 * mb
	r.balance(espacio.Person(ana.ID))

	ctx := context.Background()
	_, err := r.send(a, "nuevo", file("mas.dat", noise(2*mb)))
	refusal(t, err)
	if _, err := r.send(a, "borrar", jigd.LandFile{Path: "grande.dat", Delete: true}); err != nil {
		t.Fatalf("con la instalación llena un borrado debe entrar: %v", err)
	}
	if _, err := r.jd.Cat(ctx, a, 1, "README.md"); err != nil {
		t.Fatalf("con la instalación llena se puede leer: %v", err)
	}
	if _, err := r.jd.ProjectDelete(ctx, a, a, "ana"); err != nil {
		t.Fatalf("con la instalación llena se puede borrar el proyecto: %v", err)
	}
}

// Lo que un `land` rechazado llegó a mandar puede seguir contando en `usage` sin que `gc` lo suelte (A20 en
// docs/PETICIONES-A-JIG.md). La carpeta de un agente lo retiene; aquí se mira además el camino de jighub.
func TestRealLoRechazadoSigueOcupando(t *testing.T) {
	r := newReal(t, 512)
	r.s.Import("e", map[string]string{"README.md": "x\n"})
	_, err := r.land("e", "grande", map[string]string{"video.dat": noise(11 * mb)})
	refusal(t, err)
	r.s.Call("gc", map[string]any{"project": "e", "grace_s": 0, "repack": true})
	u := r.usage("e")
	if u.Billable() < 11*mb || u.Changes != 1 {
		t.Fatalf("ya no se retiene: %+v", u)
	}
	_, err = r.send("e", "excluido", file("web/node_modules/x.dat", noise(2*mb))) // más de 3 MiB no viaja por aquí
	refusal(t, err)
	r.s.Call("gc", map[string]any{"project": "e", "grace_s": 0, "repack": true})
	t.Logf("por el camino de jighub, lo rechazado ocupa %d bytes", r.usage("e").Billable()-u.Billable())
}

// El tope de contenido nuevo por land.
func TestRealLandDemasiadoGrande(t *testing.T) {
	newReal(t, 512) // salta con un jigd que no sabe de topes; uno anterior ni siquiera arranca con [intake]
	r := newReal(t, 512, jigdtest.Config("[intake]\nland_max_mb = 1"))
	r.s.Import("g", map[string]string{"README.md": "x\n"})
	_, err := r.land("g", "grande", map[string]string{"a.dat": noise(2 * mb)})
	if msg := refusal(t, err); !strings.Contains(msg, "el máximo por cambio es 1 MB") {
		t.Error(msg)
	}
}

// Lo que git_import deja fuera llega a la nota de la importación.
func TestRealImportacionConExcluidos(t *testing.T) {
	r := newReal(t, 512)
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("sin git")
	}
	dir := filepath.Join(r.s.Home, "origen")
	jigdtest.Write(t, dir, map[string]string{"main.go": "package main\n", "node_modules/a.js": "x\n"})
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"add", "-f", "."}, {"-c", "user.name=a", "-c", "user.email=a@example.test", "commit", "-qm", "uno"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + r.s.Home, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null"}
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	res, err := r.jd.GitImport(context.Background(), "importado", dir, "main", true)
	if err != nil {
		t.Fatal(err)
	}
	note := filtro.Excluded(res.Excluded, res.ExcludedCount)
	if res.ExcludedCount != 1 || !strings.Contains(note, "node_modules/a.js") {
		t.Errorf("excluidos: %d %q", res.ExcludedCount, note)
	}
	t.Log(note)
}
