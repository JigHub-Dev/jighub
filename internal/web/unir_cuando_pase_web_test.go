package web_test

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/jigd"
	"jighub/internal/jobs"
	"jighub/internal/proposals"
	"jighub/internal/store"
)

// «Unir cuando pase» de extremo a extremo por las pantallas: quién lo pide, quién lo cancela, qué lo desactiva y que la unión
// sola entre por el mismo trabajo que corre la cola (web.Server.RunAutoMerge). El jigd de juguete gana aquí troncos cortos.

const autoWebBase = "/equipo/jig/propuestas"

type troncoWeb struct {
	tip, origin uint64
	green       *uint64
	closed      bool
	files       map[string]string
}

type autoWeb struct {
	*env
	t *testing.T
	p store.Project
	// trunks y grafts se tocan con lastJigd.mu tomado.
	trunks map[string]*troncoWeb
	grafts []string
	// shows: contesta también la ficha de un cambio de principal y las aprobaciones (llevar al unirse las pide antes de injertar).
	shows bool
}

// hook suma al jigd de juguete lo que hace falta para una verificación previa: troncos, su verde y el injerto.
func (a *autoWeb) hook(op string, args map[string]any) (any, *jigd.Error, bool) {
	name, _ := args["trunk"].(string)
	tr := a.trunks[name]
	switch op {
	case "verify_status":
		return map[string]any{"enabled": true, "mode": "idle", "tip": 3, "reverts": []any{}}, nil, true
	case "trunk_create":
		created, _ := args["name"].(string)
		var origin uint64
		from, _ := args["origin"].(string)
		if _, err := fmt.Sscanf(from, "principal@%d", &origin); err != nil {
			return nil, &jigd.Error{Code: "InvalidArgument", Message: "origen mal escrito"}, true
		}
		if a.trunks[created] != nil {
			return nil, &jigd.Error{Code: "Conflict", Message: "el tronco ya existe"}, true
		}
		a.trunks[created] = &troncoWeb{tip: 1, origin: origin, files: map[string]string{}}
		return map[string]any{}, nil, true
	case "trunk_close":
		closing, _ := args["name"].(string)
		if c := a.trunks[closing]; c != nil {
			c.closed = true
		}
		return map[string]any{}, nil, true
	case "trunks":
		list := []any{map[string]any{"name": "principal", "state": "abierto", "tip": 3, "green": 1, "green_full": 1, "keep": true}}
		for n, x := range a.trunks {
			state := "abierto"
			if x.closed {
				state = "cerrado"
			}
			list = append(list, map[string]any{"name": n, "state": state, "tip": x.tip, "green": x.green, "keep": true,
				"origin": map[string]any{"trunk": "principal", "tx": x.origin}, "pending_graft": map[string]any{"to": "principal", "count": x.tip - 1}})
		}
		return map[string]any{"project": "jig", "open": len(list), "max": 8, "trunks": list}, nil, true
	case "log":
		if tr != nil {
			return map[string]any{"project": "jig", "tip": tr.tip, "records": []any{}}, nil, true
		}
	case "land":
		if tr == nil || args["dry_run"] == true {
			break
		}
		files, _ := args["files"].([]any)
		for _, f := range files {
			m, _ := f.(map[string]any)
			path, _ := m["path"].(string)
			switch {
			case m["delete"] == true:
				delete(tr.files, path)
			case m["content_base64"] != nil:
				b, _ := base64.StdEncoding.DecodeString(m["content_base64"].(string))
				tr.files[path] = string(b)
			default:
				tr.files[path], _ = m["content"].(string)
			}
		}
		tr.tip++
		return map[string]any{"landed": true, "tx": tr.tip, "parent": tr.tip - 1}, nil, true
	case "cat":
		if tr == nil {
			break
		}
		path, _ := args["path"].(string)
		text, ok := tr.files[path]
		if !ok {
			return nil, &jigd.Error{Code: "NotFound", Message: "no existe"}, true
		}
		return map[string]any{"tx": args["tx"], "path": path, "kind": "file", "size": len(text), "hash": "h", "mode": "0644",
			"content": text, "encoding": "utf8", "offset": 0, "length": len(text), "eof": true}, nil, true
	case "diff":
		spec, _ := args["tx"].(string)
		trunk, _, ok := strings.Cut(spec, "@")
		x := a.trunks[trunk]
		if !ok || x == nil {
			break
		}
		files := []any{}
		for path := range x.files {
			files = append(files, map[string]any{"path": path, "op": "add", "added": 1, "removed": 0})
		}
		return map[string]any{"label": map[string]any{"kind": "range"}, "matching": len(files), "shown": len(files), "next": nil, "files": files}, nil, true
	case "show":
		if a.shows && tr == nil {
			return map[string]any{"tx": args["tx"], "parent": 3, "agent": "ana", "kind": map[string]any{"type": "land"}, "motive": "la unión", "files": 1,
				"links": map[string]any{"in": []any{}, "out": []any{}}, "changes": []any{}}, nil, true
		}
	case "approvals":
		if a.shows {
			return map[string]any{"approvals": []any{}}, nil, true
		}
	case "graft":
		if args["dry_run"] == true {
			return map[string]any{"dry_run": true, "clean": true}, nil, true
		}
		source, _ := args["source"].(string)
		a.grafts = append(a.grafts, source)
		return map[string]any{"landed": true, "tx": 4}, nil, true
	}
	return nil, nil, false
}

// newAutoWeb: pia propone, diego y eva mantienen, lia solo lee y ext no es de la organización. El proyecto es público.
func newAutoWeb(t *testing.T) *autoWeb {
	t.Helper()
	ctx := context.Background()
	e := newEnv(t)
	e.login(t)
	org, err := e.q.GetOrgBySlug(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	p, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.q.SetProjectVisibility(ctx, store.SetProjectVisibilityParams{ID: p.ID, Visibility: "public"}); err != nil {
		t.Fatal(err)
	}
	p.Visibility = "public"
	for handle, role := range map[string]string{"pia": "contributor", "diego": "maintainer", "eva": "maintainer", "lia": "reader", "ext": ""} {
		e.addUser(t, handle, role, false)
	}
	a := &autoWeb{env: e, t: t, p: p, trunks: map[string]*troncoWeb{}}
	e.srv.Proposals().SetTrunkSyncInline(true)
	lastJigd.mu.Lock()
	lastJigd.hook = a.hook
	lastJigd.mu.Unlock()
	return a
}

// as cambia la sesión; "" es sin sesión.
func (a *autoWeb) as(handle string) {
	a.cookie = nil
	if handle != "" {
		a.cookie = a.loginAs(a.t, handle)
	}
}

func (a *autoWeb) propose(handle string) {
	a.t.Helper()
	a.as(handle)
	w := a.postForm(a.t, autoWebBase, url.Values{"titulo": {"Una guía"}, "modo": {"archivo"}, "ruta": {"docs/guia.md", "", ""}, "contenido": {"# Guía\n", "", ""}})
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != autoWebBase+"/1" {
		a.t.Fatalf("proponer: %d %s", w.Code, w.Body.String()[:min(len(w.Body.String()), 300)])
	}
}

func (a *autoWeb) ask(handle string) *httptest.ResponseRecorder {
	a.t.Helper()
	a.as(handle)
	return a.postSeen(a.t, autoWebBase+"/1/unir-cuando-pase", url.Values{"version": {"1"}, "titulo": {"Una guía"}})
}

func (a *autoWeb) mustAsk(handle string) {
	a.t.Helper()
	if w := a.ask(handle); w.Code != http.StatusSeeOther || !a.asked() {
		a.t.Fatalf("%s pide la unión: %d %s", handle, w.Code, w.Body.String())
	}
}

func (a *autoWeb) pr() proposals.Proposal {
	a.t.Helper()
	pr, err := a.srv.Proposals().Get(context.Background(), a.p, 1)
	if err != nil {
		a.t.Fatal(err)
	}
	return pr
}

func (a *autoWeb) asked() bool {
	a.t.Helper()
	got, err := a.srv.Proposals().AutoMergeOf(context.Background(), a.pr())
	if err != nil {
		a.t.Fatal(err)
	}
	return got != nil
}

// green deja en verde la punta del tronco de la propuesta.
func (a *autoWeb) green() {
	a.t.Helper()
	lastJigd.mu.Lock()
	defer lastJigd.mu.Unlock()
	tr := a.trunks["propuesta/1"]
	if tr == nil || tr.tip < 2 {
		a.t.Fatalf("la versión no está en su tronco: %+v", a.trunks)
	}
	g := tr.tip
	tr.green = &g
}

// run es el trabajo de la cola.
func (a *autoWeb) run() {
	a.t.Helper()
	if err := a.srv.RunAutoMerge(context.Background(), jobs.AutoMergeArgs{ProjectID: a.p.ID, ProposalID: a.pr().ID}, false); err != nil {
		a.t.Fatal(err)
	}
}

func (a *autoWeb) grafted() []string {
	lastJigd.mu.Lock()
	defer lastJigd.mu.Unlock()
	return append([]string(nil), a.grafts...)
}

// unmerged: no queda pedida, la propuesta no se unió y no se injertó nada.
func (a *autoWeb) unmerged(why string) {
	a.t.Helper()
	if a.asked() {
		a.t.Fatalf("%s: la unión sigue pedida", why)
	}
	if pr, g := a.pr(), a.grafted(); pr.State == proposals.StateMerged || len(g) != 0 {
		a.t.Fatalf("%s: estado %s, injertos %v", why, pr.State, g)
	}
}

func TestUnirCuandoPaseWebQuienLaPide(t *testing.T) {
	a := newAutoWeb(t)
	ctx := context.Background()
	a.propose("pia")

	// El botón solo lo ve quien puede unir. Contribuir basta (project.land), también a quien propuso.
	const offer = autoWebBase + "/1/unir-cuando-pase"
	for _, who := range []string{"diego", "pia"} {
		a.as(who)
		if b := a.get(t, autoWebBase+"/1").Body.String(); !strings.Contains(b, offer) {
			t.Fatalf("%q puede unir y no ve «Unir cuando pase»", who)
		}
	}
	org, err := a.q.GetOrgBySlug(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	// Haber propuesto no da permiso: con pia en solo lectura tampoco lo ve ni lo pide.
	if err := a.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: org.ID, UserID: mustUser(t, a.env, "pia").ID, Role: "reader"}); err != nil {
		t.Fatal(err)
	}
	for _, who := range []string{"", "lia", "ext", "pia"} {
		a.as(who)
		if b := a.get(t, autoWebBase+"/1").Body.String(); strings.Contains(b, offer) {
			t.Fatalf("%q ve «Unir cuando pase» sin poder unir", who)
		}
		if w := a.ask(who); w.Code != http.StatusSeeOther || a.asked() {
			t.Fatalf("%q no puede pedirla: %d, pedida=%v", who, w.Code, a.asked())
		}
	}

	// Con el número de la propuesta bajo otro proyecto no se pide la de este.
	if _, err := a.q.CreateProject(ctx, store.CreateProjectParams{OrgID: org.ID, Slug: "otro", Name: "Otro", JigdProject: "otro", Visibility: "public"}); err != nil {
		t.Fatal(err)
	}
	a.as("diego")
	w := a.postSeen(t, "/equipo/otro/propuestas/1/unir-cuando-pase", url.Values{"version": {"1"}, "titulo": {"Una guía"}})
	if w.Code != http.StatusNotFound || a.asked() {
		t.Fatalf("propuesta de otro proyecto: %d, pedida=%v", w.Code, a.asked())
	}

	// Sin haber visto el diff de la versión no se pide.
	a.as("diego")
	if w = a.postForm(t, offer, url.Values{"version": {"1"}, "titulo": {"Una guía"}}); w.Code != http.StatusUnprocessableEntity || a.asked() {
		t.Fatalf("sin ver los cambios: %d, pedida=%v", w.Code, a.asked())
	}

	a.mustAsk("diego")
	if b := a.get(t, autoWebBase+"/1").Body.String(); !strings.Contains(b, "Se unirá sola cuando") || !strings.Contains(b, "<strong>diego</strong>") || !strings.Contains(b, "/1/cancelar-union") {
		t.Fatal("quien la pidió no ve lo pedido ni cómo cancelarlo")
	}
}

func TestUnirCuandoPaseWebBloqueadaNoLaPide(t *testing.T) {
	a := newAutoWeb(t)
	a.propose("pia")
	diego := mustUser(t, a.env, "diego")
	if err := a.q.BlockProjectUser(context.Background(), store.BlockProjectUserParams{ProjectID: a.p.ID, UserID: diego.ID, Reason: "spam"}); err != nil {
		t.Fatal(err)
	}
	if w := a.ask("diego"); w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "bloqueada") || a.asked() {
		t.Fatalf("bloqueada: %d, pedida=%v", w.Code, a.asked())
	}
}

func TestUnirCuandoPaseWebArchivadoNoLaPide(t *testing.T) {
	a := newAutoWeb(t)
	a.propose("pia")
	if _, err := a.pool(t).Exec(context.Background(), "UPDATE projects SET archived_at = now() WHERE id = $1", a.p.ID); err != nil {
		t.Fatal(err)
	}
	if w := a.ask("diego"); w.Code != http.StatusForbidden || a.asked() {
		t.Fatalf("proyecto archivado: %d, pedida=%v", w.Code, a.asked())
	}
}

func TestUnirCuandoPaseWebUneLaVersionPedidaUnaVez(t *testing.T) {
	a := newAutoWeb(t)
	a.propose("pia")
	a.mustAsk("diego")
	a.run()
	if !a.asked() || len(a.grafted()) != 0 {
		t.Fatalf("sin verde ni se une ni se quita: %v", a.grafted())
	}
	a.green()
	a.run()
	a.run()
	if g := a.grafted(); len(g) != 1 || g[0] != "propuesta/1@2..propuesta/1@2" {
		t.Fatalf("se une la versión pedida y una sola vez: %v", g)
	}
	if pr := a.pr(); pr.State != proposals.StateMerged || a.asked() {
		t.Fatalf("tras unir: %s, pedida=%v", pr.State, a.asked())
	}
}

// Con pruebas sin aprobar se puede pedir: entra cuando alguien las aprueba y salen verdes, no antes.
func TestUnirCuandoPaseWebEsperaLaAprobacionDeLasPruebas(t *testing.T) {
	a := newAutoWeb(t)
	a.propose("ext")
	a.mustAsk("diego")
	a.run()
	if !a.asked() || len(a.grafted()) != 0 {
		t.Fatalf("sin aprobar las pruebas: pedida=%v, %v", a.asked(), a.grafted())
	}
	lastJigd.mu.Lock()
	tip := a.trunks["propuesta/1"].tip
	lastJigd.mu.Unlock()
	if tip != 1 {
		t.Fatalf("el código de fuera subió al tronco sin aprobación: @%d", tip)
	}
	a.as("diego")
	if w := a.postSeen(t, autoWebBase+"/1/aprobar-pruebas", url.Values{"version": {"1"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("aprobar las pruebas: %d %s", w.Code, w.Body.String())
	}
	a.run()
	if !a.asked() || len(a.grafted()) != 0 {
		t.Fatalf("aprobadas pero sin verde: pedida=%v, %v", a.asked(), a.grafted())
	}
	a.green()
	a.run()
	if g := a.grafted(); len(g) != 1 || a.pr().State != proposals.StateMerged {
		t.Fatalf("aprobadas y en verde: %v", g)
	}
}

func TestUnirCuandoPaseWebPierdeElPermisoAntesDelVerde(t *testing.T) {
	ctx := context.Background()
	for name, lose := range map[string]func(*autoWeb, store.User){
		"le quitan el rol": func(a *autoWeb, u store.User) {
			org, err := a.q.GetOrgBySlug(ctx, "equipo")
			if err != nil {
				a.t.Fatal(err)
			}
			if err := a.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: org.ID, UserID: u.ID, Role: "reader"}); err != nil {
				a.t.Fatal(err)
			}
		},
		"le desactivan la cuenta": func(a *autoWeb, u store.User) {
			if err := a.q.SetUserDisabled(ctx, store.SetUserDisabledParams{ID: u.ID, DisabledAt: pgtype.Timestamptz{Time: time.Now(), Valid: true}}); err != nil {
				a.t.Fatal(err)
			}
		},
		"le bloquean en el proyecto": func(a *autoWeb, u store.User) {
			if err := a.q.BlockProjectUser(ctx, store.BlockProjectUserParams{ProjectID: a.p.ID, UserID: u.ID, Reason: "spam"}); err != nil {
				a.t.Fatal(err)
			}
		},
		"archivan el proyecto": func(a *autoWeb, _ store.User) {
			if _, err := a.pool(a.t).Exec(ctx, "UPDATE projects SET archived_at = now() WHERE id = $1", a.p.ID); err != nil {
				a.t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			a := newAutoWeb(t)
			a.propose("pia")
			a.mustAsk("diego")
			lose(a, mustUser(t, a.env, "diego"))
			a.green()
			a.run()
			a.unmerged(name)
		})
	}
}

func TestUnirCuandoPaseWebSeDesactiva(t *testing.T) {
	for name, happen := range map[string]func(*autoWeb){
		"versión nueva": func(a *autoWeb) {
			pia := mustUser(a.t, a.env, "pia")
			if _, err := a.srv.Proposals().AddRevision(context.Background(), a.p, pia, 1, proposals.Input{Files: []proposals.FileInput{{Path: "docs/guia.md", Content: []byte("# Otra\n")}}}); err != nil {
				a.t.Fatal(err)
			}
		},
		"vuelve a borrador": func(a *autoWeb) {
			a.as("pia")
			if w := a.postForm(a.t, autoWebBase+"/1/borrador", url.Values{}); w.Code != http.StatusSeeOther {
				a.t.Fatalf("borrador: %d", w.Code)
			}
		},
		"se cierra y se reabre": func(a *autoWeb) {
			a.as("pia")
			if w := a.postForm(a.t, autoWebBase+"/1/cerrar", url.Values{}); w.Code != http.StatusSeeOther {
				a.t.Fatalf("cerrar: %d", w.Code)
			}
			if w := a.postForm(a.t, autoWebBase+"/1/reabrir", url.Values{}); w.Code != http.StatusSeeOther {
				a.t.Fatalf("reabrir: %d", w.Code)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			a := newAutoWeb(t)
			a.propose("pia")
			a.mustAsk("diego")
			happen(a)
			// El verde que llegue después, de la versión que sea, no la une.
			lastJigd.mu.Lock()
			for _, tr := range a.trunks {
				g := tr.tip
				tr.green = &g
			}
			lastJigd.mu.Unlock()
			a.run()
			a.unmerged(name)
		})
	}
}

func TestUnirCuandoPaseWebQuienLaCancela(t *testing.T) {
	a := newAutoWeb(t)
	a.propose("pia")
	a.mustAsk("diego")
	for _, who := range []string{"", "lia", "ext"} {
		a.as(who)
		a.postForm(t, autoWebBase+"/1/cancelar-union", url.Values{})
		if !a.asked() {
			t.Fatalf("%q no puede cancelarla", who)
		}
	}
	for _, who := range []string{"pia", "eva", "diego"} { // quien propuso, otra que puede unir y quien la pidió
		if !a.asked() {
			a.mustAsk("diego")
		}
		a.as(who)
		if w := a.postForm(t, autoWebBase+"/1/cancelar-union", url.Values{}); w.Code != http.StatusSeeOther || a.asked() {
			t.Fatalf("%s la cancela: %d, pedida=%v", who, w.Code, a.asked())
		}
	}
	a.green()
	a.run()
	a.unmerged("cancelada")
}

func TestUnirCuandoPaseWebNoRevelaNadaAQuienNoLaVe(t *testing.T) {
	a := newAutoWeb(t)
	a.propose("pia")
	const mark = "Se une sola cuando pase la verificación"
	a.as("")
	if b := a.get(t, autoWebBase).Body.String(); !strings.Contains(b, "Una guía") || strings.Contains(b, mark) {
		t.Fatal("sin pedirla la lista no lleva la marca")
	}
	a.mustAsk("diego")

	// Pública: la marca y el estado se ven, quién la pidió no.
	for _, who := range []string{"", "ext"} {
		a.as(who)
		if b := a.get(t, autoWebBase).Body.String(); !strings.Contains(b, mark) || strings.Contains(b, "diego") {
			t.Fatalf("lista para %q: marca sin nombre", who)
		}
		b := a.get(t, autoWebBase+"/1").Body.String()
		if !strings.Contains(b, "Se unirá sola cuando") || strings.Contains(b, "diego") || strings.Contains(b, "/1/cancelar-union") {
			t.Fatalf("propuesta para %q: estado sin nombre y sin cancelar", who)
		}
	}

	// Privada: quien no la ve no se entera de nada, ni puede cancelarla.
	if _, err := a.q.SetProjectVisibility(context.Background(), store.SetProjectVisibilityParams{ID: a.p.ID, Visibility: "private"}); err != nil {
		t.Fatal(err)
	}
	a.srv.ClearCacheForTest()
	for _, who := range []string{"", "ext"} {
		a.as(who)
		for _, path := range []string{autoWebBase, autoWebBase + "/1"} {
			if w := a.get(t, path); w.Code != http.StatusNotFound || strings.Contains(w.Body.String(), mark) || strings.Contains(w.Body.String(), "Se unirá sola") {
				t.Fatalf("%q en %s: %d", who, path, w.Code)
			}
		}
	}
	a.as("ext")
	if w := a.postForm(t, autoWebBase+"/1/cancelar-union", url.Values{}); w.Code != http.StatusNotFound || !a.asked() {
		t.Fatalf("cancelar sin verla: %d, pedida=%v", w.Code, a.asked())
	}
}
