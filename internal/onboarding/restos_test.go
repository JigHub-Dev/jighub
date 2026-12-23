package onboarding_test

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/jigd"
	"jighub/internal/store"
)

// trasEscribir actúa alrededor de lo que jig escribe al crear desde una plantilla, que es donde un alta puede quedar a medias.
type trasEscribir struct {
	*jigd.Client
	after    func(project string)
	ficha    func(*jigd.Info) // cambia la ficha de un proyecto que ya existe
	troncos  int              // troncos que dice tener (0: los de verdad)
	ocupado  bool             // `project_delete` se niega por carpetas ocupadas
	rechaza  string           // la escritura se niega con este código sin escribir
	pierde   bool             // jig escribe y la respuesta no llega
	noLlega  func(project string)
	trasTree func(project string) // una vez, tras leer el árbol
	alBorrar func()
	niega    *jigd.Error       // `project_delete` contesta esto sin borrar
	borrados int               // veces que se pidió borrar
	puntas   map[string]uint64 // las que se pidió que jig comprobara
	id       string            // el id que se pidió que jig comprobara
}

func (j *trasEscribir) ExpectDelete(ctx context.Context, projectID string, heads map[string]uint64) (context.Context, error) {
	j.id, j.puntas = projectID, heads
	return j.Client.ExpectDelete(ctx, projectID, heads)
}

func (j *trasEscribir) Tree(ctx context.Context, project string, tx uint64, dir string) (jigd.Tree, error) {
	out, err := j.Client.Tree(ctx, project, tx, dir)
	if err == nil && j.trasTree != nil {
		hook := j.trasTree
		j.trasTree = nil
		hook(project)
	}
	return out, err
}

func (j *trasEscribir) ProjectCreateFiles(ctx context.Context, project string, files []jigd.SourceFile, human, agent string) (jigd.Created, error) {
	if j.rechaza != "" {
		return jigd.Created{}, &jigd.Error{Op: "project_create", Code: j.rechaza}
	}
	if j.noLlega != nil {
		j.noLlega(project)
		return jigd.Created{}, jigd.ErrUnavailable
	}
	out, err := j.Client.ProjectCreateFiles(ctx, project, files, human, agent)
	if err == nil && j.after != nil {
		j.after(project)
		j.after = nil
	}
	if j.pierde {
		return jigd.Created{}, jigd.ErrUnavailable
	}
	return out, err
}

func (j *trasEscribir) ProjectInfo(ctx context.Context, project string) (jigd.Info, error) {
	info, err := j.Client.ProjectInfo(ctx, project)
	if err == nil && j.ficha != nil && project != "base" {
		j.ficha(&info)
	}
	return info, err
}

func (j *trasEscribir) Trunks(ctx context.Context, project string) (jigd.TrunksResult, error) {
	out, err := j.Client.Trunks(ctx, project)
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
	return j.Client.ProjectDelete(ctx, project, confirm, agent)
}

// altaDesdeBase crea name desde la plantilla «base» de acme.
func (e *env) altaDesdeBase(name, vis string) error {
	_, err := e.desde(e.owner, e.org, "acme/base", name, vis)
	return err
}

// ocupaElNombre registra en jighub otro proyecto con el mismo nombre corto, así que el alta falla al registrar.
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

// apunteDe son los apuntes de ese nombre de jig y por qué se quedan.
func (e *env) apunteDe(name string) (n int, kept string) {
	e.t.Helper()
	if err := e.db.QueryRow(e.ctx, `SELECT count(*), coalesce(max(kept), '') FROM project_import_writes WHERE jigd_project = $1`, name).Scan(&n, &kept); err != nil {
		e.t.Fatal(err)
	}
	return n, kept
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

// jig escribe y la respuesta se pierde: se demuestra que es suyo por la huella del árbol y se borra.
func TestAltaSinRespuestaSeDeshace(t *testing.T) {
	e := newEnv(t)
	e.plantilla("base", authz.VisPrivate)
	e.svc.JD = &trasEscribir{Client: e.jd.client, pierde: true}
	if err := e.altaDesdeBase("copia", authz.VisPrivate); err == nil {
		t.Fatal("sin respuesta debía fallar")
	}
	e.nadaQuedo("copia")
}

// Lo que alguien ya usó no se borra: queda apuntado, contando en la cuota, y el repaso tampoco lo toca.
func TestNoSeBorraLoQueYaSeUso(t *testing.T) {
	e := newEnv(t)
	e.plantilla("base", authz.VisPrivate)
	cases := map[string]struct {
		set func(*trasEscribir)
		why string
	}{
		"con-cambios": {func(j *trasEscribir) {
			j.after = func(p string) {
				e.jd.srv.Land(p, "", "de alguien", map[string]string{"nuevo.txt": "x\n"})
				e.ocupaElNombre(p)
			}
		}, "cambios posteriores"},
		"publico":   {func(j *trasEscribir) { j.ficha = func(i *jigd.Info) { i.Public = true } }, "es público"},
		"derivados": {func(j *trasEscribir) { j.ficha = func(i *jigd.Info) { i.Derivatives = []string{"copia"} } }, "tiene derivados"},
		"troncos":   {func(j *trasEscribir) { j.troncos = 2 }, "tiene otros troncos"},
		"ocupado":   {func(j *trasEscribir) { j.ocupado = true }, "carpetas ocupadas"},
	}
	for name, c := range cases {
		j := &trasEscribir{Client: e.jd.client, after: e.ocupaElNombre}
		c.set(j)
		e.svc.JD = j
		if err := e.altaDesdeBase(name, authz.VisPrivate); err == nil {
			t.Fatalf("%s: debía fallar", name)
		}
		e.svc.Sweep(e.ctx)
		if !e.enJig(name) {
			t.Fatalf("%s: se borró un proyecto usado", name)
		}
		if n, kept := e.apunteDe(name); n != 1 || e.plazas() != 1 || !strings.Contains(kept, c.why) {
			t.Fatalf("%s: apuntes=%d plazas=%d motivo=%q", name, n, e.plazas(), kept)
		}
		// Si el nombre ya es de otro proyecto (se borró y alguien lo volvió a crear), el apunte sobra y no se toca nada.
		if _, err := e.db.Exec(e.ctx, `UPDATE project_import_writes SET made_ms = 1, made_id = '' WHERE jigd_project = $1`, name); err != nil {
			t.Fatal(err)
		}
		j.ficha = nil
		e.svc.Sweep(e.ctx)
		if n, _ := e.apunteDe(name); !e.enJig(name) || n != 0 {
			t.Fatalf("%s: con el nombre reutilizado: en jig=%v apuntes=%d", name, e.enJig(name), n)
		}
	}
}

// jig comprueba las puntas al borrar y se niega: el proyecto se queda y sigue apuntado, con el motivo.
func TestJigSeNiegaABorrar(t *testing.T) {
	e := newEnv(t)
	e.plantilla("base", authz.VisPrivate)
	cases := map[string]struct{ code, reason, why string }{
		"movido":     {"Conflict", "head_moved", "cambió en jig después de comprobarlo"},
		"esperando":  {"Conflict", "pending", "tiene cambios esperando para entrar"},
		"con-tronco": {"InvalidArgument", "expect_head_needs_every_trunk", "tiene otros troncos"},
		"otro-id":    {"ProjectMismatch", "", "cambió mientras se comprobaba"},
	}
	for name, c := range cases {
		j := &trasEscribir{Client: e.jd.client, after: e.ocupaElNombre,
			niega: &jigd.Error{Op: "project_delete", Code: c.code, Details: json.RawMessage(`{"reason":"` + c.reason + `"}`)}}
		e.svc.JD = j
		if err := e.altaDesdeBase(name, authz.VisPrivate); err == nil {
			t.Fatalf("%s: debía fallar", name)
		}
		e.svc.Sweep(e.ctx)
		if n, kept := e.apunteDe(name); j.borrados != 2 || !e.enJig(name) || n != 1 || e.plazas() != 1 || !strings.Contains(kept, c.why) {
			t.Fatalf("%s: borrados=%d en jig=%v apuntes=%d plazas=%d motivo=%q", name, j.borrados, e.enJig(name), n, e.plazas(), kept)
		}
		info, err := e.jd.client.ProjectInfo(e.ctx, name)
		if err != nil {
			t.Fatal(err)
		}
		if j.id != info.ProjectID || len(j.puntas) != 1 || j.puntas["principal"] != info.Tip {
			t.Fatalf("%s: se pidió comprobar %q %v; era %q @%d", name, j.id, j.puntas, info.ProjectID, info.Tip)
		}
		// Lo apuntado se quita para que no lo recoja el repaso de los siguientes casos.
		if _, err := e.db.Exec(e.ctx, `DELETE FROM project_import_writes WHERE jigd_project = $1`, name); err != nil {
			t.Fatal(err)
		}
	}
}

// jig no llega a escribir y, entretanto, otro crea ese nombre: no es de este alta y no se borra.
func TestNoSeBorraElProyectoDeOtro(t *testing.T) {
	e := newEnv(t)
	e.plantilla("base", authz.VisPrivate)
	made := false
	e.svc.JD = &trasEscribir{Client: e.jd.client, noLlega: func(p string) {
		if made {
			return
		}
		made = true
		e.jd.srv.Create(p, map[string]string{"secreto.txt": "s\n"})
	}}
	if err := e.altaDesdeBase("copia", authz.VisPrivate); err == nil {
		t.Fatal("sin respuesta debía fallar")
	}
	e.svc.Sweep(e.ctx)
	if !e.enJig("copia") {
		t.Fatal("se borró el proyecto de otro")
	}
}

// La organización se hace privada mientras jig escribe: un proyecto pedido público no queda registrado ni queda en jig.
func TestAltaPublicaEnUnaOrganizacionQueSeVuelvePrivada(t *testing.T) {
	e := newEnv(t)
	e.plantilla("base", authz.VisPublic)
	e.svc.JD = &trasEscribir{Client: e.jd.client, after: func(string) {
		if err := e.q.SetOrgPrivate(e.ctx, store.SetOrgPrivateParams{ID: e.org.ID, Private: true}); err != nil {
			t.Error(err)
		}
	}}
	err := e.altaDesdeBase("copia", authz.VisPublic)
	if accounts.KindOf(err) != accounts.KindInvalid {
		t.Fatalf("debía rechazarse: %v", err)
	}
	e.nadaQuedo("copia")
}

// Un land entra justo después de comprobar que el proyecto es de este alta: se compara con la punta comprobada, no con la que haya
// después.
func TestUnLandMientrasSeDemuestraNoSeBorra(t *testing.T) {
	e := newEnv(t)
	e.plantilla("base", authz.VisPrivate)
	j := &trasEscribir{Client: e.jd.client}
	// El árbol de la plantilla también se lee antes de escribir: el enganche se pone cuando jig ya escribió.
	j.after = func(string) {
		j.trasTree = func(p string) { e.jd.srv.Land(p, "", "de alguien", map[string]string{"nuevo.txt": "x\n"}) }
	}
	j.pierde = true
	e.svc.JD = j
	// Sin ficha no se apunta qué creó jig y hay que demostrarlo por el árbol.
	if err := e.altaDesdeBase("copia", authz.VisPrivate); err == nil {
		t.Fatal("sin respuesta debía fallar")
	}
	e.svc.Sweep(e.ctx)
	if n, _ := e.apunteDe("copia"); !e.enJig("copia") || n != 1 {
		t.Fatalf("se borró con el land dentro: en jig=%v apuntes=%d", e.enJig("copia"), n)
	}
}

// Sin espacio o sin disco jig no escribió nada: la plaza no espera al repaso.
func TestRechazoPorEspacioNoDejaPlazaTomada(t *testing.T) {
	e := newEnv(t)
	e.plantilla("base", authz.VisPrivate)
	for _, code := range []string{"QuotaExceeded", "DiskFull"} {
		e.svc.JD = &trasEscribir{Client: e.jd.client, rechaza: code}
		name := strings.ToLower(code)
		if err := e.altaDesdeBase(name, authz.VisPrivate); err == nil {
			t.Fatalf("%s: debía fallar", code)
		}
		e.nadaQuedo(name)
	}
}

// Los borrados lentos no gastan todo el repaso: lo que no cabe queda para el siguiente.
func TestElRepasoNoEmpiezaBorradosSinTiempo(t *testing.T) {
	e := newEnv(t)
	e.plantilla("base", authz.VisPrivate)
	j := &trasEscribir{Client: e.jd.client, ocupado: true}
	e.svc.JD = j
	for _, name := range []string{"uno", "dos"} {
		j.after = e.ocupaElNombre
		if err := e.altaDesdeBase(name, authz.VisPrivate); err == nil {
			t.Fatalf("%s: debía fallar", name)
		}
	}
	var tarde time.Duration
	e.svc.Now = func() time.Time { return time.Now().Add(tarde) }
	j.ocupado, j.alBorrar = false, func() { tarde += 10 * time.Minute }
	e.svc.Sweep(e.ctx)
	if n := e.apuntesEnTotal(); n != 1 {
		t.Fatalf("tras un repaso quedan %d", n)
	}
	e.svc.Sweep(e.ctx)
	if n := e.apuntesEnTotal(); n != 0 {
		t.Fatalf("tras dos repasos quedan %d", n)
	}
}
