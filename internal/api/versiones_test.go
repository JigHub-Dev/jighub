package api_test

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/jigd"
	"jighub/internal/releases"
	"jighub/internal/store"
	"jighub/internal/trunks"
)

// relJig es un jigd con un árbol fijo de dos archivos (lo que Versiones necesita para armar los paquetes).
type relJig struct{}

var relTree = map[string]string{"README.md": "# app\n", "src/main.go": "package main\n"}

func (relJig) Tree(_ context.Context, _ string, tx uint64, path string) (jigd.Tree, error) {
	t := jigd.Tree{Tx: tx, Path: path}
	file := func(name, path string) jigd.TreeEntry {
		hash := "h:" + path
		return jigd.TreeEntry{Name: name, Path: path, Kind: "file", Size: int64(len(relTree[path])), Mode: "0644", Hash: &hash}
	}
	if path == "" {
		t.Entries = []jigd.TreeEntry{file("README.md", "README.md"), {Name: "src", Path: "src", Kind: "dir"}}
	} else if path == "src" {
		t.Entries = []jigd.TreeEntry{file("main.go", "src/main.go")}
	}
	return t, nil
}

func (relJig) Blobs(_ context.Context, _ string, _ uint64, hashes []string) (map[string][]byte, error) {
	out := map[string][]byte{}
	for _, h := range hashes {
		out[h] = []byte(relTree[strings.TrimPrefix(h, "h:")])
	}
	return out, nil
}

func (relJig) StreamContent(_ context.Context, _ string, _ uint64, path string, w io.Writer) (int64, error) {
	n, err := io.WriteString(w, relTree[path])
	return int64(n), err
}

// markJig guarda los marcadores que crea y los troncos de jig (P1); los marcadores de un tronco que no es `principal` van aparte.
type markJig struct {
	markers []jigd.MarkerInfo
	other   map[string][]jigd.MarkerInfo // por tronco que no es principal
	trunks  []jigd.TrunkInfo
	max     int
}

func (m *markJig) Trunks(context.Context, string) (jigd.TrunksResult, error) {
	all := append([]jigd.TrunkInfo{{Name: "principal", State: "abierto", Tip: 6, Keep: true}}, m.trunks...)
	open := 0
	for _, t := range all {
		if !t.IsClosed() {
			open++
		}
	}
	for i := 1; i < len(all); i++ {
		all[i].PendingGraft = &jigd.PendingGraft{To: "principal", Count: 2}
	}
	return jigd.TrunksResult{Trunks: all, Open: open, Max: m.max}, nil
}
func (m *markJig) TrunkCreate(_ context.Context, _ string, in jigd.TrunkCreateInput) error {
	for _, t := range m.trunks {
		if t.Name == in.Name {
			return &jigd.Error{Op: "trunk_create", Code: "Conflict", Message: "el tronco " + in.Name + " existe"}
		}
	}
	m.trunks = append(m.trunks, jigd.TrunkInfo{Name: in.Name, State: "abierto", Purpose: in.Purpose, CreatedBy: in.By, Origin: &jigd.Origin{Trunk: "principal", Tx: 4}, Tip: 3})
	return nil
}

// closed es el `Closed` de jig: en un tronco cerrado no se cierra otra vez ni se tocan marcadores.
func (m *markJig) closed(name string) error {
	for _, t := range m.trunks {
		if t.Name == name && t.IsClosed() {
			return &jigd.Error{Code: "Closed", Message: "el tronco " + name + " está cerrado"}
		}
	}
	return nil
}

func (m *markJig) TrunkClose(_ context.Context, _ string, in jigd.TrunkCloseInput) error {
	if err := m.closed(in.Name); err != nil {
		return err
	}
	for i := range m.trunks {
		if m.trunks[i].Name == in.Name {
			m.trunks[i].State, m.trunks[i].GraftedTo, m.trunks[i].ClosedReason, m.trunks[i].ClosedMs = "cerrado", in.GraftedTo, in.Reason, 7000
			return nil
		}
	}
	return &jigd.Error{Op: "trunk_close", Code: "NotFound", Message: "el tronco " + in.Name + " no existe"}
}
func (m *markJig) Markers(ctx context.Context, _ string) (jigd.MarkersResult, error) {
	if t := jigd.TrunkOf(ctx); t != "" {
		return jigd.MarkersResult{Markers: m.other[t]}, nil
	}
	tip := uint64(6)
	return jigd.MarkersResult{Reserved: []jigd.ReservedMarker{{Name: "verde", Tx: &tip}, {Name: "punta", Tx: &tip}}, Markers: m.markers}, nil
}
func (m *markJig) MarkCreate(ctx context.Context, _, name, kind string, tx uint64, reason, by string) error {
	if err := m.closed(jigd.TrunkOf(ctx)); err != nil {
		return err
	}
	if t := jigd.TrunkOf(ctx); t != "" {
		if m.other == nil {
			m.other = map[string][]jigd.MarkerInfo{}
		}
		m.other[t] = append(m.other[t], jigd.MarkerInfo{Name: name, Kind: kind, Tx: tx, Reason: reason, CreatedBy: by})
		return nil
	}
	for _, x := range m.markers {
		if x.Name == name {
			return &jigd.Error{Code: "Conflict", Message: "el nombre ya se usó"}
		}
	}
	m.markers = append(m.markers, jigd.MarkerInfo{Name: name, Kind: kind, Tx: tx, Reason: reason, CreatedBy: by})
	return nil
}
func (m *markJig) MarkMove(_ context.Context, _, name string, tx uint64, _, _ string) error {
	for i := range m.markers {
		if m.markers[i].Name == name {
			if m.markers[i].Kind == "fixed" {
				return &jigd.Error{Code: "Conflict", Message: "un marcador fijo no se mueve"}
			}
			m.markers[i].Tx = tx
			return nil
		}
	}
	return &jigd.Error{Code: "NotFound", Message: "no existe ese marcador"}
}
func (m *markJig) MarkDelete(_ context.Context, _, name, _, _ string) error {
	for i := range m.markers {
		if m.markers[i].Name == name {
			m.markers = append(m.markers[:i], m.markers[i+1:]...)
			return nil
		}
	}
	return &jigd.Error{Code: "Forbidden", Message: "ese marcador está protegido"}
}

func (f *fixture) maintains(t *testing.T, u store.User, p store.Project) {
	t.Helper()
	err := f.q.SetProjectUserRole(context.Background(), store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: p.ID, UserID: &u.ID, Role: "maintainer"})
	if err != nil {
		t.Fatal(err)
	}
}

func (f *fixture) withReleases(t *testing.T) {
	t.Helper()
	tr := trunks.New(f.q, &markJig{max: 4})
	f.a.SetReleases(api.ReleaseTools{
		Rels:   releases.New(f.q, relJig{}, tr, nil, t.TempDir()),
		Trunks: tr,
		Principal: func(context.Context, store.Project) (trunks.PrincipalState, error) {
			return trunks.PrincipalState{Tip: 6, Green: 6}, nil
		},
		Refresh: func(context.Context, store.Project, uint64) bool { return true },
		Slot:    func(uuid.UUID, uuid.UUID, string) (func(), bool) { return func() {}, true },
		Body:    func(_ http.ResponseWriter, r io.Reader) io.Reader { return r },
		Mtime: func(context.Context, store.Project, uint64) time.Time {
			return time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
		},
	})
}

func TestReleasesAPI(t *testing.T) {
	f := setup(t)
	f.withReleases(t)
	base := "/api/v1/projects/acme/abierto"
	reader := f.token(t, f.ana, f.ana, authz.ProjectRead)
	maint := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectLand)

	// Sin versiones: la lista está vacía y «latest» no existe.
	if code, _, arr, _ := f.get(base+"/releases", ""); code != 200 || len(arr) != 0 {
		t.Fatalf("lista vacía: %d %v", code, arr)
	}
	if code, o, _, _ := f.get(base+"/releases/latest", ""); code != 404 || errCode(o) != "not_found" {
		t.Fatalf("sin última: %d %v", code, o)
	}
	// Crear exige project.land: ni sin token ni con uno de solo lectura.
	if code, _, _ := f.send("POST", base+"/releases", "", `{"tag":"v0.1"}`); code != 401 {
		t.Fatalf("sin token: %d", code)
	}
	if code, o, _ := f.send("POST", base+"/releases", reader, `{"tag":"v0.1"}`); code != 403 || errCode(o) != "forbidden" {
		t.Fatalf("solo lectura: %d %v", code, o)
	}
	// Generar notas pide land y no guarda nada.
	if code, _, _ := f.send("POST", base+"/releases/generate-notes", "", `{}`); code != 401 {
		t.Fatalf("notas sin token: %d", code)
	}
	if code, o, _ := f.send("POST", base+"/releases/generate-notes", reader, `{}`); code != 403 || errCode(o) != "forbidden" {
		t.Fatalf("notas con solo lectura: %d %v", code, o)
	}
	if code, o, _ := f.send("POST", base+"/releases/generate-notes", maint, `{"tx":4}`); code != 200 || o["tx"] != float64(4) || o["notes"] == nil {
		t.Fatalf("notas: %d %v", code, o)
	}
	if code, o, _ := f.send("POST", base+"/releases/generate-notes", maint, `{"previous_tag":"no-existe"}`); code != 422 {
		t.Fatalf("notas desde una que no existe: %d %v", code, o)
	}
	// El número que toca: pide land, no crea nada y, sin versiones, es el primero.
	if code, o, _, _ := f.get(base+"/next-release", reader); code != 403 || errCode(o) != "forbidden" {
		t.Fatalf("siguiente con solo lectura: %d %v", code, o)
	}
	if code, o, _, _ := f.get(base+"/next-release?tx=4", maint); code != 200 || o["tag"] != "v0.1.0" || o["level"] != "primera" {
		t.Fatalf("siguiente: %d %v", code, o)
	}
	if code, _, _, _ := f.get(base+"/next-release?tx=nada", maint); code != 422 {
		t.Fatalf("siguiente con un tx que no es número: %d", code)
	}
	// Un borrador solo lo ven quienes pueden hacer land.
	code, o, _ := f.send("POST", base+"/releases", maint, `{"tag":"v0.1","title":"Primera","notes":"Notas **dos**.","tx":4}`)
	if code != 201 || o["state"] != "draft" || o["tx"] != float64(4) || o["notes"] != "Notas **dos**." {
		t.Fatalf("borrador: %d %v", code, o)
	}
	if code, _, arr, _ := f.get(base+"/releases", ""); code != 200 || len(arr) != 0 {
		t.Fatalf("el anónimo no ve borradores: %d %v", code, arr)
	}
	if code, _, _, _ := f.get(base+"/releases/v0.1", reader); code != 404 {
		t.Fatalf("un lector no ve el borrador: %d", code)
	}
	if code, _, arr, _ := f.get(base+"/releases", maint); code != 200 || len(arr) != 1 {
		t.Fatalf("quien hace land ve el borrador: %d %v", code, arr)
	}
	// Editar título, notas y «preliminar» (campos sueltos).
	if code, o, _ := f.send("PATCH", base+"/releases/v0.1", maint, `{"title":"Primera versión","prerelease":true}`); code != 200 || o["title"] != "Primera versión" || o["prerelease"] != true || o["notes"] != "Notas **dos**." {
		t.Fatalf("editar: %d %v", code, o)
	}
	if code, _, _ := f.send("PATCH", base+"/releases/v0.1", reader, `{"title":"x"}`); code != 403 {
		t.Fatalf("editar sin land: %d", code)
	}
	if code, o, _ := f.send("PATCH", base+"/releases/v0.1", maint, `{"title":"  "}`); code != 422 || errCode(o) != "invalid" {
		t.Fatalf("título vacío: %d %v", code, o)
	}
	// Publicar: crea el marcador fijo y empieza a preparar los archivos.
	if code, _, _ := f.send("POST", base+"/releases/v0.1/publish", reader, `{}`); code != 403 {
		t.Fatalf("publicar sin land: %d", code)
	}
	code, o, _ = f.send("POST", base+"/releases/v0.1/publish", maint, `{}`)
	if code != 200 || o["state"] != "published" || o["published_at"] == nil {
		t.Fatalf("publicar: %d %v", code, o)
	}
	if code, o, _ := f.send("POST", base+"/releases/v0.1/publish", maint, `{}`); code != 422 {
		t.Fatalf("publicar otra vez: %d %v", code, o)
	}
	// Se publica directo con otra etiqueta; las repetidas y las reservadas se rechazan.
	if code, o, _ := f.send("POST", base+"/releases", maint, `{"tag":"v0.2","tx":6,"publish":true}`); code != 201 || o["state"] != "published" || o["prev_tag"] != "v0.1" {
		t.Fatalf("publicar directo: %d %v", code, o)
	}
	for _, tag := range []string{"v0.2", "latest", "ultima", "nueva", "verde", "12"} {
		if code, o, _ := f.send("POST", base+"/releases", maint, `{"tag":"`+tag+`","tx":6}`); code != 422 || errCode(o) != "invalid" {
			t.Fatalf("etiqueta %q: %d %v", tag, code, o)
		}
	}
	if code, o, _ := f.send("POST", base+"/releases", maint, `{"tag":"futura","tx":99}`); code != 422 {
		t.Fatalf("@N inexistente: %d %v", code, o)
	}
	// Lista pública, la última y el detalle con resumen y archivos con su suma.
	code, _, arr, _ := f.get(base+"/releases", "")
	if code != 200 || len(arr) != 2 || arr[0].(map[string]any)["tag"] != "v0.2" {
		t.Fatalf("lista: %d %v", code, arr)
	}
	if code, o, _, _ := f.get(base+"/releases/latest", ""); code != 200 || o["tag"] != "v0.2" {
		t.Fatalf("última: %d %v", code, o)
	}
	// «La última» va por número de versión; una anterior solo si se fija a mano.
	if code, o, _ := f.send("PATCH", base+"/releases/v0.1", maint, `{"latest":true}`); code != 422 {
		t.Fatalf("fijar una preliminar: %d %v", code, o)
	}
	if code, o, _ := f.send("PATCH", base+"/releases/v0.1", maint, `{"prerelease":false,"latest":true}`); code != 200 || o["marked_latest"] != true || o["trunk"] != "principal" {
		t.Fatalf("fijar la anterior: %d %v", code, o)
	}
	if code, o, _, _ := f.get(base+"/releases/latest", ""); code != 200 || o["tag"] != "v0.1" {
		t.Fatalf("la fijada: %d %v", code, o)
	}
	if code, o, _ := f.send("PATCH", base+"/releases/v0.1", maint, `{"latest":false}`); code != 200 || o["marked_latest"] != nil {
		t.Fatalf("dejar de fijar: %d %v", code, o)
	}
	if code, o, _, _ := f.get(base+"/releases/latest", ""); code != 200 || o["tag"] != "v0.2" {
		t.Fatalf("vuelve a mandar el número: %d %v", code, o)
	}
	// Desde un tronco que no existe no se crea nada, y `tag` ya trae el suyo.
	if code, o, _ := f.send("POST", base+"/releases", maint, `{"tag":"v0.2.1","trunk":"nada"}`); code != 422 || errCode(o) != "invalid" {
		t.Fatalf("tronco inexistente: %d %v", code, o)
	}
	if code, o, _ := f.send("POST", base+"/releases/generate-notes", maint, `{"tag":"v0.2","trunk":"v1"}`); code != 422 {
		t.Fatalf("notas con tag y trunk: %d %v", code, o)
	}
	var assets []any
	for i := 0; i < 100; i++ {
		_, o, _, _ = f.get(base+"/releases/v0.1", "")
		assets, _ = o["assets"].([]any)
		if len(assets) == 2 && assets[0].(map[string]any)["state"] == "ready" && assets[1].(map[string]any)["state"] == "ready" {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if len(assets) != 2 || o["summary"] == nil || o["notes"] != "Notas **dos**." {
		t.Fatalf("detalle: %v", o)
	}
	a0 := assets[0].(map[string]any)
	if a0["state"] != "ready" || len(a0["sha256"].(string)) != 64 || a0["size"].(float64) <= 0 ||
		a0["download_url"] != "https://hub.example.com/acme/abierto/versiones/v0.1/descargar/"+a0["name"].(string) {
		t.Fatalf("archivo: %v", a0)
	}
	if n, ok := a0["downloads"].(float64); !ok || n != 0 {
		t.Fatalf("descargas: %v", a0["downloads"])
	}
	// Una versión publicada no se borra; un borrador sí.
	if code, o, _ := f.send("DELETE", base+"/releases/v0.1", maint, ""); code != 409 || errCode(o) != "conflict" || !strings.Contains(fmt.Sprint(o), "jh version retirar") {
		t.Fatalf("borrar publicada: %d %v", code, o)
	}
	if code, _, _ := f.send("POST", base+"/releases", maint, `{"tag":"v0.3"}`); code != 201 {
		t.Fatalf("borrador: %d", code)
	}
	if code, _, _ := f.send("DELETE", base+"/releases/v0.3", maint, ""); code != 204 {
		t.Fatalf("borrar borrador: %d", code)
	}
	if code, _, _, _ := f.get(base+"/releases/v9", ""); code != 404 {
		t.Fatalf("inexistente: %d", code)
	}
}

// Un nombre protegido pide mantener, también por la API y al publicar una versión; un token sin project.settings no hereda el rol.
func TestProtectedMarkersAPI(t *testing.T) {
	f := setup(t)
	f.withReleases(t)
	f.maintains(t, f.ana, f.pub) // project.settings lo pide quien mantiene; en el proyecto abierto ana solo contribuye
	base := "/api/v1/projects/acme/abierto"
	short := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectLand)
	full := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectLand, authz.ProjectSettings)

	if code, o, _ := f.send("PUT", base+"/protected-markers", short, `{"patterns":["v*"]}`); code != 403 {
		t.Fatalf("ajuste sin project.settings: %d %v", code, o)
	}
	if code, o, _ := f.send("PUT", base+"/protected-markers", full, `{}`); code != 422 {
		t.Fatalf("sin lista: %d %v", code, o)
	}
	if code, o, _ := f.send("PUT", base+"/protected-markers", full, `{"patterns":["v?"]}`); code != 422 {
		t.Fatalf("patrón malo: %d %v", code, o)
	}
	if code, o, _ := f.send("PUT", base+"/protected-markers", full, `{"patterns":["V*"]}`); code != 200 {
		t.Fatalf("guardar: %d %v", code, o)
	}
	if code, o, _, _ := f.get(base+"/protected-markers", ""); code != 200 || len(o["patterns"].([]any)) != 1 || o["patterns"].([]any)[0] != "v*" {
		t.Fatalf("leer: %d %v", code, o)
	}
	if code, o, _ := f.send("POST", base+"/markers", short, `{"name":"v1","kind":"fixed","tx":2,"reason":"x"}`); code != 403 || errCode(o) != "forbidden" {
		t.Fatalf("marcador protegido: %d %v", code, o)
	}
	if code, o, _ := f.send("POST", base+"/releases", short, `{"tag":"v2","publish":true}`); code != 403 || errCode(o) != "forbidden" {
		t.Fatalf("publicar al crear: %d %v", code, o)
	}
	if code, o, _ := f.send("POST", base+"/releases", short, `{"tag":"v3"}`); code != 201 {
		t.Fatalf("un borrador se guarda: %d %v", code, o)
	}
	if code, o, _ := f.send("POST", base+"/releases/v3/publish", short, ""); code != 403 {
		t.Fatalf("publicar borrador: %d %v", code, o)
	}
	if code, o, _ := f.send("DELETE", base+"/releases/v3", short, ""); code != 403 {
		t.Fatalf("borrar borrador: %d %v", code, o)
	}
	if code, o, _ := f.send("POST", base+"/releases/v3/publish", full, ""); code != 200 {
		t.Fatalf("quien mantiene publica: %d %v", code, o)
	}
}

// El token de un agente con project.settings añade patrones protegidos, pero no los quita; la persona sí.
func TestProtectedMarkersAgentAPI(t *testing.T) {
	f := setup(t)
	f.withReleases(t)
	f.maintains(t, f.ana, f.pub)
	f.maintains(t, f.bot, f.pub)
	path := "/api/v1/projects/acme/abierto/protected-markers"
	bot := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectSettings)
	ana := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectSettings)

	if code, o, _ := f.send("PUT", path, bot, `{"patterns":["v*"]}`); code != 200 {
		t.Fatalf("el agente añade: %d %v", code, o)
	}
	if code, o, _ := f.send("PUT", path, bot, `{"patterns":[]}`); code != 403 || errCode(o) != "forbidden" {
		t.Fatalf("el agente quita: %d %v", code, o)
	}
	if code, o, _, _ := f.get(path, ana); code != 200 || len(o["patterns"].([]any)) != 1 {
		t.Fatalf("sigue puesto: %d %v", code, o)
	}
	if code, o, _ := f.send("PUT", path, ana, `{"patterns":[]}`); code != 200 {
		t.Fatalf("la persona quita: %d %v", code, o)
	}
}

func TestMarkersAndTrunksAPI(t *testing.T) {
	f := setup(t)
	f.withReleases(t)
	base := "/api/v1/projects/acme/abierto"
	reader := f.token(t, f.ana, f.ana, authz.ProjectRead)
	maint := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectLand, authz.ProjectTrunks)
	// old es un token de antes del permiso de troncos: lleva todo lo que entonces bastaba.
	old := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectLand, authz.ProjectSettings)

	code, _, arr, _ := f.get(base+"/markers", "")
	if code != 200 || len(arr) != 1 || arr[0].(map[string]any)["name"] != "verde" || arr[0].(map[string]any)["kind"] != "server" {
		t.Fatalf("marcadores del servidor: %d %v", code, arr)
	}
	if code, _, _ := f.send("POST", base+"/markers", reader, `{"name":"estable","kind":"moving","tx":3}`); code != 403 {
		t.Fatalf("crear sin land: %d", code)
	}
	if code, o, _ := f.send("POST", base+"/markers", maint, `{"name":"estable","kind":"moving","tx":3,"reason":"la rama buena"}`); code != 201 || o["kind"] != "moving" || o["tx"] != float64(3) {
		t.Fatalf("crear móvil: %d %v", code, o)
	}
	if code, o, _ := f.send("POST", base+"/markers", maint, `{"name":"@v1","kind":"fixed","tx":2,"reason":"primera"}`); code != 201 || o["name"] != "v1" {
		t.Fatalf("crear fijo: %d %v", code, o)
	}
	// jig guarda el motivo de cada marcador: sin él se rechaza antes de llamarlo.
	if code, o, _ := f.send("POST", base+"/markers", maint, `{"name":"sin","kind":"fixed","tx":2}`); code != 422 {
		t.Fatalf("crear sin motivo: %d %v", code, o)
	}
	// Los errores de jig salen con su código y su texto.
	if code, o, _ := f.send("POST", base+"/markers", maint, `{"name":"estable","kind":"moving","tx":3,"reason":"otra"}`); code != 409 || errCode(o) != "conflict" {
		t.Fatalf("nombre usado: %d %v", code, o)
	}
	if code, o, _ := f.send("POST", base+"/markers/v1/move", maint, `{"tx":4,"reason":"no"}`); code != 409 {
		t.Fatalf("mover uno fijo: %d %v", code, o)
	}
	if code, o, _ := f.send("POST", base+"/markers/nada/move", maint, `{"tx":4,"reason":"no"}`); code != 404 {
		t.Fatalf("mover uno que no existe: %d %v", code, o)
	}
	if code, o, _ := f.send("POST", base+"/markers", maint, `{"name":"verde","kind":"fixed","tx":3}`); code != 422 {
		t.Fatalf("nombre reservado: %d %v", code, o)
	}
	if code, o, _ := f.send("POST", base+"/markers/estable/move", maint, `{"tx":5,"reason":"avanza"}`); code != 200 || o["tx"] != float64(5) {
		t.Fatalf("mover: %d %v", code, o)
	}
	if code, o, _ := f.send("POST", base+"/markers/estable/move", maint, `{}`); code != 422 {
		t.Fatalf("mover sin @N: %d %v", code, o)
	}
	_, _, arr, _ = f.get(base+"/markers", "")
	if len(arr) != 3 {
		t.Fatalf("lista tras crear: %v", arr)
	}
	if code, _, _ := f.send("DELETE", base+"/markers/estable", reader, ""); code != 403 {
		t.Fatalf("borrar sin land: %d", code)
	}
	if code, _, _ := f.send("DELETE", base+"/markers/estable?reason=ya+no", maint, ""); code != 204 {
		t.Fatalf("borrar: %d", code)
	}
	if code, o, _ := f.send("DELETE", base+"/markers/verde", maint, ""); code != 422 {
		t.Fatalf("borrar del servidor: %d %v", code, o)
	}
	if code, o, _ := f.send("DELETE", base+"/markers/estable?reason=x", maint, ""); code != 403 || errCode(o) != "forbidden" {
		t.Fatalf("Forbidden de jig: %d %v", code, o)
	}

	// Troncos: principal primero, el cupo de jig y lo que da cada tronco.
	code, o, _, _ := f.get(base+"/trunks", "")
	ts, _ := o["trunks"].([]any)
	if code != 200 || len(ts) != 1 || ts[0].(map[string]any)["name"] != "principal" || ts[0].(map[string]any)["principal"] != true || o["open"] != float64(1) || o["max"] != float64(4) || o["tip"] != float64(6) {
		t.Fatalf("troncos: %d %v", code, o)
	}
	if _, has := o["supports_trunks"]; has {
		t.Fatalf("jig ya tiene troncos: no hay bandera de soporte: %v", o)
	}
	// Crear un tronco pide project.land y, aparte, project.trunks: un token de antes no lo gana.
	if code, o, _ := f.send("POST", base+"/trunks", old, `{"name":"v1","purpose":"mantenimiento"}`); code != 403 || errCode(o) != "forbidden" {
		t.Fatalf("crear con un token de antes: %d %v", code, o)
	}
	if code, o, _ := f.send("POST", base+"/trunks", f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectTrunks), `{"name":"v1","purpose":"mantenimiento"}`); code != 403 {
		t.Fatalf("solo project.trunks no basta: %d %v", code, o)
	}
	if code, _, _ := f.send("POST", base+"/trunks", reader, `{"name":"v1","purpose":"mantenimiento"}`); code != 403 {
		t.Fatalf("crear con solo lectura: %d", code)
	}
	if code, o, _ := f.send("POST", base+"/trunks", maint, `{"name":"Mal Nombre","purpose":"mantenimiento"}`); code != 422 || errCode(o) != "invalid" {
		t.Fatalf("nombre inválido: %d %v", code, o)
	}
	if code, o, _ := f.send("POST", base+"/trunks", maint, `{"name":"v1","purpose":"mantenimiento 1.x","origin":"@4"}`); code != 201 || o["name"] != "v1" || o["state"] != "open" || o["ahead"] != float64(2) {
		t.Fatalf("crear tronco: %d %v", code, o)
	}
	if code, o, _ := f.send("POST", base+"/trunks", maint, `{"name":"v1","purpose":"repetido"}`); code != 409 || errCode(o) != "conflict" {
		t.Fatalf("tronco repetido: %d %v", code, o)
	}
	if code, o, _ := f.send("POST", base+"/trunks", maint, `{"name":"v2","purpose":"origen raro","origin":"xx"}`); code != 422 {
		t.Fatalf("origen mal escrito: %d %v", code, o)
	}
	// Marcadores de un tronco: aparte de los de principal.
	if code, _, _ := f.send("POST", base+"/markers?trunk=v1", maint, `{"name":"rc1","kind":"fixed","tx":3,"reason":"candidata"}`); code != 201 {
		t.Fatalf("marcador en v1: %d", code)
	}
	if code, _, arr, _ := f.get(base+"/markers?trunk=v1", ""); code != 200 || len(arr) != 1 || arr[0].(map[string]any)["name"] != "rc1" {
		t.Fatalf("marcadores de v1: %d %v", code, arr)
	}
	// Cerrar: pide land, anota dónde terminó y el motivo, y un tronco que no existe es 404.
	if code, _, _ := f.send("POST", base+"/trunks/v1/close", reader, `{}`); code != 403 {
		t.Fatalf("cerrar con solo lectura: %d", code)
	}
	if code, o, _ := f.send("POST", base+"/trunks/v1/close", old, `{}`); code != 403 {
		t.Fatalf("cerrar con un token de antes: %d %v", code, o)
	}
	if code, o, _ := f.send("POST", base+"/trunks/v1/close", maint, `{"reason":"ya no hace falta","grafted_to":"principal"}`); code != 200 || o["state"] != "closed" || o["grafted_to"] != "principal" || o["close_reason"] != "ya no hace falta" {
		t.Fatalf("cerrar: %d %v", code, o)
	}
	if code, o, _ := f.send("POST", base+"/trunks/v1/close", maint, `{}`); code != 409 || errCode(o) != "conflict" {
		t.Fatalf("cerrar dos veces: %d %v", code, o)
	}
	if code, o, _ := f.send("POST", base+"/markers?trunk=v1", maint, `{"name":"rc2","kind":"fixed","tx":3,"reason":"tarde"}`); code != 409 || errCode(o) != "conflict" {
		t.Fatalf("marcador en un tronco cerrado: %d %v", code, o)
	}
	if code, o, _ := f.send("POST", base+"/trunks/nada/close", maint, ""); code != 404 || errCode(o) != "not_found" {
		t.Fatalf("cerrar uno que no existe: %d %v", code, o)
	}
	if code, o, _ := f.send("POST", base+"/trunks/principal/close", maint, ""); code != 422 {
		t.Fatalf("principal no se cierra: %d %v", code, o)
	}
	// Los ajustes de troncos, con el rol que hace falta: lo que decide es el permiso del token.
	if err := f.q.UpsertOrgMember(context.Background(), store.UpsertOrgMemberParams{OrgID: f.org.ID, UserID: f.ana.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	if code, o, _ := f.send("PATCH", base+"/trunk-settings", old, `{"per_owner":3}`); code != 403 {
		t.Fatalf("ajustar con un token de antes: %d %v", code, o)
	}
	if code, o, _ := f.send("PATCH", base+"/trunk-settings", f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectSettings, authz.ProjectTrunks), `{"per_owner":3}`); code != 200 {
		t.Fatalf("ajustar con los dos permisos: %d %v", code, o)
	}
}

func TestReleasesPrivateProject(t *testing.T) {
	f := setup(t)
	f.withReleases(t)
	base := "/api/v1/projects/acme/cerrado"
	maint := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectLand)
	reader := f.token(t, f.ana, f.ana, authz.ProjectRead)
	outsider := f.token(t, f.beto, f.beto, authz.ProjectRead)
	if code, _, _ := f.send("POST", base+"/releases", maint, `{"tag":"v1","tx":3,"publish":true}`); code != 201 {
		t.Fatalf("crear: %d", code)
	}
	for _, p := range []string{"/releases", "/releases/v1", "/releases/latest", "/markers", "/trunks"} {
		if code, _, _, _ := f.get(base+p, ""); code != 404 {
			t.Errorf("anónimo en %s: %d", p, code)
		}
		if code, _, _, _ := f.get(base+p, outsider); code != 404 {
			t.Errorf("ajeno en %s: %d", p, code)
		}
		if code, _, _, _ := f.get(base+p, reader); code != 200 {
			t.Errorf("token de solo lectura en %s: %d", p, code)
		}
	}
}
