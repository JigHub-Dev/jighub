package onboarding_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/jigd"
	"jighub/internal/onboarding"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// trasEscribir actúa justo después de que jig escribe, que es donde una importación puede quedar a medias.
type trasEscribir struct {
	onboarding.Jigd
	after   func(project string)
	ficha   func(*jigd.Info) // cambia la ficha de un proyecto que ya existe
	troncos int              // troncos que dice tener (0: los de verdad)
	ocupado bool             // `project_delete` se niega por carpetas ocupadas
	rechaza string           // `git_import` se niega con este código sin escribir
	// escribiendo: jig dice que la escritura sigue en marcha.
	escribiendo bool
	trasLog     func(project string) // una vez, tras leer el historial
	alBorrar    func()
	niega       *jigd.Error       // `project_delete` contesta esto sin borrar
	borrados    int               // veces que se pidió borrar
	puntas      map[string]uint64 // las que se pidió que jig comprobara
	id          string            // el id que se pidió que jig comprobara
}

func (j *trasEscribir) ExpectDelete(ctx context.Context, projectID string, heads map[string]uint64) (context.Context, error) {
	j.id, j.puntas = projectID, heads
	return j.Jigd.ExpectDelete(ctx, projectID, heads)
}

func (j *trasEscribir) Log(ctx context.Context, project string, from, to uint64, limit int) (jigd.LogResult, error) {
	out, err := j.Jigd.Log(ctx, project, from, to, limit)
	if err == nil && j.trasLog != nil {
		j.trasLog(project)
		j.trasLog = nil
	}
	return out, err
}

func (j *trasEscribir) ImportStatus(ctx context.Context, project string) (jigd.ImportStatus, error) {
	if j.escribiendo {
		return jigd.ImportStatus{State: "importing"}, nil
	}
	return j.Jigd.ImportStatus(ctx, project)
}

func (j *trasEscribir) GitImport(ctx context.Context, project, repo, branch string, history bool) (jigd.GitImported, error) {
	if j.rechaza != "" {
		return jigd.GitImported{}, &jigd.Error{Op: "git_import", Code: j.rechaza}
	}
	out, err := j.Jigd.GitImport(ctx, project, repo, branch, history)
	if err == nil && j.after != nil {
		j.after(project)
		j.after = nil
	}
	return out, err
}

func (j *trasEscribir) ProjectInfo(ctx context.Context, project string) (jigd.Info, error) {
	info, err := j.Jigd.ProjectInfo(ctx, project)
	if err == nil && j.ficha != nil {
		j.ficha(&info)
	}
	return info, err
}

func (j *trasEscribir) Trunks(ctx context.Context, project string) (jigd.TrunksResult, error) {
	out, err := j.Jigd.Trunks(ctx, project)
	for len(out.Trunks) < j.troncos {
		out.Trunks = append(out.Trunks, jigd.TrunkInfo{})
	}
	return out, err
}

func (j *trasEscribir) ProjectDelete(ctx context.Context, project, confirm, agent string) (jigd.Deleted, error) {
	j.borrados++
	if j.niega != nil {
		return jigd.Deleted{}, j.niega
	}
	if j.ocupado {
		return jigd.Deleted{}, &jigd.Error{Op: "project_delete", Code: "Conflict", Details: json.RawMessage(`{"reason":"busy_folders","folders":["alguien-1"]}`)}
	}
	if j.alBorrar != nil {
		j.alBorrar()
	}
	return j.Jigd.ProjectDelete(ctx, project, confirm, agent)
}

func (e *env) startRepo(name string, history bool, vis string) store.ProjectImport {
	e.t.Helper()
	root, _ := os.MkdirTemp("", "jhg")
	e.t.Cleanup(func() { os.RemoveAll(root) })
	gs := serveGit(e.t, sampleRepo(e.t, root), "")
	imp, err := e.svc.StartImport(e.ctx, e.caller(e.owner), onboarding.ImportRequest{Org: e.org, URL: gs.URL + "/demo.git", Name: name, Visibility: vis, History: history})
	if err != nil {
		e.t.Fatal(err)
	}
	e.drain()
	return imp
}

func (e *env) run(id uuid.UUID, final bool) error {
	return e.svc.Run(rls.WithOrg(e.ctx, e.org.ID), id, final)
}

// ocupaElNombre registra en jighub otro proyecto con el mismo nombre corto, así que el alta de la importación falla.
func (e *env) ocupaElNombre(slug string) {
	e.t.Helper()
	if _, err := e.q.AdoptOrCreateProject(e.ctx, store.AdoptOrCreateProjectParams{OrgID: e.org.ID, Slug: slug, Name: slug, JigdProject: "otro-" + slug, Visibility: authz.VisPrivate}); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) enJig(name string) bool {
	e.t.Helper()
	names, err := e.jd.client.Projects(e.ctx)
	if err != nil {
		e.t.Fatal(err)
	}
	return slices.Contains(names, name)
}

func (e *env) apuntes(id uuid.UUID) (n int) {
	e.t.Helper()
	if err := e.db.QueryRow(e.ctx, `SELECT count(*) FROM project_import_writes WHERE import_id = $1`, id).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

// plazas es cuántos proyectos cuenta la cuota además de los registrados.
func (e *env) plazas() int {
	e.t.Helper()
	usage, err := e.q.OrgUsage(e.ctx, e.org.ID)
	if err != nil {
		e.t.Fatal(err)
	}
	var registered int
	if err := e.db.QueryRow(e.ctx, `SELECT count(*) FROM projects WHERE org_id = $1`, e.org.ID).Scan(&registered); err != nil {
		e.t.Fatal(err)
	}
	return int(usage.Projects) - registered
}

// El alta falla después de que jig escribió: lo escrito se borra, y reanudar vuelve a importarlo.
func TestImportacionQueFallaTrasEscribirNoDejaHuerfano(t *testing.T) {
	e := newEnv(t)
	j := &trasEscribir{Jigd: e.jd.client, after: e.ocupaElNombre}
	e.svc.JD = j
	imp := e.startRepo("demo", true, authz.VisPrivate)
	if err := e.run(imp.ID, false); err != nil {
		t.Fatal(err)
	}
	got := e.importState(imp.ID)
	if got.State != onboarding.StFailed || got.ErrorCode != onboarding.CodeName {
		t.Fatalf("estado: %s %s %q", got.State, got.ErrorCode, got.Error)
	}
	if e.enJig(imp.JigdProject) {
		t.Fatal("el proyecto quedó huérfano en jig")
	}
	if e.apuntes(imp.ID) != 0 || got.JigdDoneAt.Valid || e.plazas() != 0 {
		t.Fatalf("quedó apuntado: apuntes=%d jigd_done=%v plazas=%d", e.apuntes(imp.ID), got.JigdDoneAt.Valid, e.plazas())
	}
	if _, err := e.db.Exec(e.ctx, `DELETE FROM projects WHERE jigd_project = $1`, "otro-demo"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Resume(e.ctx, e.caller(e.owner), imp.ID, ""); err != nil {
		t.Fatal(err)
	}
	e.drain()
	if err := e.run(imp.ID, false); err != nil {
		t.Fatal(err)
	}
	if got := e.importState(imp.ID); got.State != onboarding.StDone || !e.enJig(imp.JigdProject) || e.apuntes(imp.ID) != 0 {
		t.Fatalf("reanudada: %s %q", got.State, got.Error)
	}
}

// jig escribe y la respuesta se pierde en el último intento: se demuestra que es suyo (por la punta con historia, o porque jig
// repite su respuesta sin ella) y se borra.
func TestImportacionSinRespuestaEnElUltimoIntentoSeDeshace(t *testing.T) {
	e := newEnv(t)
	l := &lostJigd{Jigd: e.jd.client}
	e.svc.JD = l
	for name, history := range map[string]bool{"con-historia": true, "sin-historia": false} {
		imp := e.startRepo(name, history, authz.VisPrivate)
		l.lose.Store(true)
		if err := e.run(imp.ID, true); err != nil {
			t.Fatal(err)
		}
		if got := e.importState(imp.ID); got.State != onboarding.StFailed {
			t.Fatalf("%s: %s %q", name, got.State, got.Error)
		}
		if e.enJig(imp.JigdProject) || e.apuntes(imp.ID) != 0 {
			t.Fatalf("%s: quedó huérfano (apuntes=%d)", name, e.apuntes(imp.ID))
		}
	}
}

// Lo que alguien ya usó no se borra: queda apuntado, contando en la cuota, y el repaso tampoco lo toca.
func TestNoSeBorraLoQueYaSeUso(t *testing.T) {
	e := newEnv(t)
	cases := map[string]func(*trasEscribir){
		"con-cambios": func(j *trasEscribir) {
			j.after = func(p string) {
				e.jd.srv.Land(p, "", "de alguien", map[string]string{"nuevo.txt": "x\n"})
				e.ocupaElNombre("con-cambios")
			}
		},
		"publico":   func(j *trasEscribir) { j.ficha = func(i *jigd.Info) { i.Public = true } },
		"derivados": func(j *trasEscribir) { j.ficha = func(i *jigd.Info) { i.Derivatives = []string{"copia"} } },
		"troncos":   func(j *trasEscribir) { j.troncos = 2 },
		"ocupado":   func(j *trasEscribir) { j.ocupado = true },
	}
	for name, set := range cases {
		j := &trasEscribir{Jigd: e.jd.client, after: e.ocupaElNombre}
		set(j)
		e.svc.JD = j
		imp := e.startRepo(name, true, authz.VisPrivate)
		if err := e.run(imp.ID, false); err != nil {
			t.Fatal(err)
		}
		e.svc.Sweep(e.ctx)
		got := e.importState(imp.ID)
		if got.State != onboarding.StFailed {
			t.Fatalf("%s: %s %q", name, got.State, got.Error)
		}
		if !e.enJig(imp.JigdProject) {
			t.Fatalf("%s: se borró un proyecto usado", name)
		}
		if !got.JigdDoneAt.Valid { // jig lo sigue teniendo: reanudar lo registra, no lo vuelve a escribir
			t.Fatalf("%s: se olvidó que jig ya tiene el proyecto", name)
		}
		if e.apuntes(imp.ID) != 1 || e.plazas() != 1 {
			t.Fatalf("%s: apuntes=%d plazas=%d", name, e.apuntes(imp.ID), e.plazas())
		}
		// Si el nombre ya es de otro proyecto (se borró y alguien lo volvió a crear), el apunte sobra y no se toca nada.
		if _, err := e.db.Exec(e.ctx, `UPDATE project_import_writes SET made_ms = 1, made_id = '' WHERE import_id = $1`, imp.ID); err != nil {
			t.Fatal(err)
		}
		j.ficha = nil
		e.svc.Sweep(e.ctx)
		if !e.enJig(imp.JigdProject) || e.apuntes(imp.ID) != 0 {
			t.Fatalf("%s: con el nombre reutilizado: en jig=%v apuntes=%d", name, e.enJig(imp.JigdProject), e.apuntes(imp.ID))
		}
	}
}

// jig comprueba las puntas al borrar y se niega: el proyecto se queda, sigue apuntado y a quien importó se le dice una sola vez.
func TestJigSeNiegaABorrarYSeAvisaUnaVez(t *testing.T) {
	e := newEnv(t)
	cases := map[string]struct{ code, reason, aviso string }{
		"movido":     {"Conflict", "head_moved", "cambió en jig después de comprobarlo"},
		"esperando":  {"Conflict", "pending", "tiene cambios esperando para entrar"},
		"con-tronco": {"InvalidArgument", "expect_head_needs_every_trunk", "tiene otros troncos"},
		"otro-id":    {"ProjectMismatch", "", ""}, // el siguiente repaso decide: no se avisa de algo que quizá ya no está
	}
	for name, c := range cases {
		j := &trasEscribir{Jigd: e.jd.client, after: e.ocupaElNombre,
			niega: &jigd.Error{Op: "project_delete", Code: c.code, Details: json.RawMessage(`{"reason":"` + c.reason + `"}`)}}
		e.svc.JD = j
		imp := e.startRepo(name, true, authz.VisPrivate)
		if err := e.run(imp.ID, false); err != nil {
			t.Fatal(err)
		}
		e.svc.Sweep(e.ctx)
		got := e.importState(imp.ID)
		if j.borrados != 2 || !e.enJig(imp.JigdProject) || !got.JigdDoneAt.Valid || e.apuntes(imp.ID) != 1 || e.plazas() != 1 {
			t.Fatalf("%s: borrados=%d en jig=%v jigd_done=%v apuntes=%d plazas=%d", name, j.borrados, e.enJig(imp.JigdProject), got.JigdDoneAt.Valid, e.apuntes(imp.ID), e.plazas())
		}
		info, err := e.jd.client.ProjectInfo(e.ctx, imp.JigdProject)
		if err != nil {
			t.Fatal(err)
		}
		if j.id != info.ProjectID || len(j.puntas) != 1 || j.puntas["principal"] != info.Tip {
			t.Fatalf("%s: se pidió comprobar %q %v; era %q @%d", name, j.id, j.puntas, info.ProjectID, info.Tip)
		}
		// Un fallo de otra clase entre medias no hace que el mismo aviso se repita.
		if _, err := e.db.Exec(e.ctx, `UPDATE project_import_writes SET kept = 'otra cosa' WHERE import_id = $1`, imp.ID); err != nil {
			t.Fatal(err)
		}
		e.svc.Sweep(e.ctx)
		want := 1
		if c.aviso == "" {
			want = 0
		}
		if n := strings.Count(string(e.importState(imp.ID).Log), "No se borró lo que la importación"); n != want || !strings.Contains(string(e.importState(imp.ID).Log), c.aviso) {
			t.Fatalf("%s: avisos=%d en %s", name, n, e.importState(imp.ID).Log)
		}
		// Lo apuntado se quita para que no lo recoja el repaso de los siguientes casos.
		if _, err := e.db.Exec(e.ctx, `DELETE FROM project_import_writes WHERE import_id = $1`, imp.ID); err != nil {
			t.Fatal(err)
		}
	}
}

// El primer intento no llega a escribir y, antes del último, otro crea ese nombre: no es de la importación y no se borra.
func TestNoSeBorraElProyectoDeOtro(t *testing.T) {
	e := newEnv(t)
	f := &failingJigd{Jigd: e.jd.client}
	f.fail.Store(true)
	e.svc.JD = f
	imp := e.startRepo("demo", true, authz.VisPrivate)
	if err := e.run(imp.ID, false); err == nil {
		t.Fatal("sin respuesta debía reintentarse")
	}
	if _, err := e.jd.client.ProjectCreate(e.ctx, imp.JigdProject, map[string]string{"secreto.txt": "s\n"}, "", ""); err != nil {
		t.Fatal(err)
	}
	if err := e.run(imp.ID, true); err != nil {
		t.Fatal(err)
	}
	e.svc.Sweep(e.ctx)
	if got := e.importState(imp.ID); got.State != onboarding.StFailed {
		t.Fatalf("%s %q", got.State, got.Error)
	}
	if !e.enJig(imp.JigdProject) {
		t.Fatal("se borró el proyecto de otro")
	}
}

// La organización se hace privada mientras jig escribe: el proyecto entra privado en vez de quedar fuera.
func TestImportarPublicoEnUnaOrganizacionQueSeVuelvePrivada(t *testing.T) {
	e := newEnv(t)
	e.svc.JD = &trasEscribir{Jigd: e.jd.client, after: func(string) {
		if err := e.q.SetOrgPrivate(e.ctx, store.SetOrgPrivateParams{ID: e.org.ID, Private: true}); err != nil {
			t.Error(err)
		}
	}}
	imp := e.startRepo("demo", true, authz.VisPublic)
	if err := e.run(imp.ID, false); err != nil {
		t.Fatal(err)
	}
	got := e.importState(imp.ID)
	if got.State != onboarding.StDone || got.ProjectID == nil {
		t.Fatalf("%s %q", got.State, got.Error)
	}
	projects, err := e.q.ListProjectsByJigdName(e.ctx, imp.JigdProject)
	if err != nil || len(projects) != 1 {
		t.Fatalf("registrados: %d %v", len(projects), err)
	}
	if projects[0].Visibility != authz.VisPrivate || e.apuntes(imp.ID) != 0 {
		t.Fatalf("visibilidad=%s apuntes=%d", projects[0].Visibility, e.apuntes(imp.ID))
	}
}

// Un land entra justo después de comprobar que el proyecto es de la importación: se compara con la punta comprobada, no con la que
// haya después.
func TestUnLandMientrasSeDemuestraNoSeBorra(t *testing.T) {
	e := newEnv(t)
	l := &lostJigd{Jigd: e.jd.client}
	e.svc.JD = &trasEscribir{Jigd: l, trasLog: func(p string) {
		e.jd.srv.Land(p, "", "de alguien", map[string]string{"nuevo.txt": "x\n"})
	}}
	imp := e.startRepo("demo", true, authz.VisPrivate)
	l.lose.Store(true)
	if err := e.run(imp.ID, true); err != nil {
		t.Fatal(err)
	}
	e.svc.Sweep(e.ctx)
	if !e.enJig(imp.JigdProject) || e.apuntes(imp.ID) != 1 {
		t.Fatalf("se borró con el land dentro: en jig=%v apuntes=%d", e.enJig(imp.JigdProject), e.apuntes(imp.ID))
	}
}

func TestElClonSeConservaMientrasHayaAlgoSinIdentificar(t *testing.T) {
	e := newEnv(t)
	l := &lostJigd{Jigd: e.jd.client}
	j := &trasEscribir{Jigd: l, escribiendo: true}
	e.svc.JD = j
	imp := e.startRepo("demo", true, authz.VisPrivate)
	l.lose.Store(true)
	if err := e.run(imp.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.Exec(e.ctx, `UPDATE project_imports SET finished_at = now() - interval '2 days' WHERE id = $1`, imp.ID); err != nil {
		t.Fatal(err)
	}
	clon := filepath.Join(e.svc.WorkDir, "importaciones", imp.ID.String(), "repo.git")
	e.svc.Sweep(e.ctx)
	if _, err := os.Stat(clon); err != nil {
		t.Fatalf("se borró el clon que hace falta para demostrarlo: %v", err)
	}
	j.escribiendo = false
	e.svc.Sweep(e.ctx)
	if e.enJig(imp.JigdProject) || e.apuntes(imp.ID) != 0 {
		t.Fatalf("no se deshizo: apuntes=%d", e.apuntes(imp.ID))
	}
}

// Sin espacio o sin disco jig no escribió nada: la plaza no espera al repaso.
func TestRechazoPorEspacioNoDejaPlazaTomada(t *testing.T) {
	e := newEnv(t)
	for _, code := range []string{"QuotaExceeded", "DiskFull"} {
		e.svc.JD = &trasEscribir{Jigd: e.jd.client, rechaza: code}
		imp := e.startRepo(strings.ToLower(code), true, authz.VisPrivate)
		if err := e.run(imp.ID, true); err != nil {
			t.Fatal(err)
		}
		if e.apuntes(imp.ID) != 0 || e.plazas() != 0 {
			t.Fatalf("%s: apuntes=%d plazas=%d", code, e.apuntes(imp.ID), e.plazas())
		}
	}
}

// Los borrados lentos no gastan todo el repaso: lo que no cabe queda para el siguiente.
func TestElRepasoNoEmpiezaBorradosSinTiempo(t *testing.T) {
	e := newEnv(t)
	j := &trasEscribir{Jigd: e.jd.client, ocupado: true}
	e.svc.JD = j
	var imps []store.ProjectImport
	for _, name := range []string{"uno", "dos"} {
		j.after = e.ocupaElNombre
		imp := e.startRepo(name, true, authz.VisPrivate)
		if err := e.run(imp.ID, false); err != nil {
			t.Fatal(err)
		}
		imps = append(imps, imp)
	}
	var tarde time.Duration
	e.svc.Now = func() time.Time { return time.Now().Add(tarde) }
	j.ocupado, j.alBorrar = false, func() { tarde += 10 * time.Minute }
	left := func() (n int) { return e.apuntes(imps[0].ID) + e.apuntes(imps[1].ID) }
	e.svc.Sweep(e.ctx)
	if left() != 1 {
		t.Fatalf("tras un repaso quedan %d", left())
	}
	e.svc.Sweep(e.ctx)
	if left() != 0 {
		t.Fatalf("tras dos repasos quedan %d", left())
	}
}
