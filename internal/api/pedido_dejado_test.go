package api_test

import (
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/authz"
	"jighub/internal/store"
)

// dejar deja un archivo y devuelve su ficha.
func dejar(t *testing.T, f *fixture, ruta, token, cuerpo string) map[string]any {
	t.Helper()
	code, obj, _ := f.send("POST", ruta, token, cuerpo)
	if code != 201 {
		t.Fatalf("dejar en %s: %d %v", ruta, code, obj)
	}
	return obj["file"].(map[string]any)
}

// dejados son los nombres de la lista en campo de lo que contesta ruta.
func dejados(t *testing.T, f *fixture, ruta, token, campo string) string {
	t.Helper()
	code, obj, _ := f.send("GET", ruta, token, "")
	if code != 200 {
		t.Fatalf("leer %s: %d %v", ruta, code, obj)
	}
	list, _ := obj[campo].([]any)
	var out []string
	for _, x := range list {
		out = append(out, x.(map[string]any)["name"].(string))
	}
	return strings.Join(out, " ")
}

// Lo dejado en una sub-tarea sale en el pedido entero; con el mismo nombre es una versión más, y solo lo quita quien puede.
func TestLoDejadoEnUnPedido(t *testing.T) {
	f := setup(t)
	ana, bot, base := pedidoAPI(t, f)
	if code, obj, _ := f.send("POST", base+"/issues", ana, `{"title":"Que se pueda exportar"}`); code != 201 {
		t.Fatalf("el issue: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", base+"/issues/1/plan", bot, `{"tasks":[{"id":"a","title":"El archivo"},{"id":"b","title":"El botón"}]}`); code != 201 {
		t.Fatalf("el plan: %d %v", code, obj)
	}

	code, obj, _ := f.send("POST", base+"/requests/2/files", bot, `{"name":"resultado.md","text":"primero"}`)
	if code != 201 || obj["public"] != true || !strings.Contains(obj["note"].(string), "cualquiera") {
		t.Fatalf("dejar: %d %v", code, obj)
	}
	first := obj["file"].(map[string]any)
	id := first["id"].(string)
	if first["kind"] != "markdown" || first["rev"] != float64(1) || first["agent"] != true || first["request"] != float64(2) ||
		!strings.HasSuffix(first["url"].(string), "/acme/abierto/pedido-archivo/"+id) {
		t.Fatalf("la ficha: %v", first)
	}
	if got := dejados(t, f, base+"/requests/1/files", "", "files"); got != "resultado.md" {
		t.Fatalf("en el pedido entero: %q", got)
	}
	if got := dejados(t, f, base+"/requests/1", "", "left"); got != "resultado.md" {
		t.Fatalf("con el pedido: %q", got)
	}

	second := dejar(t, f, base+"/requests/1/files", bot, `{"name":"Resultado.md","text":"segundo"}`)
	if second["id"] != id || second["rev"] != float64(2) {
		t.Fatalf("el mismo nombre es una versión: %v", second)
	}
	code, obj, _ = f.send("GET", base+"/request-files/"+id, "", "")
	if versions, _ := obj["versions"].([]any); code != 200 || obj["text"] != "segundo" || len(versions) != 2 {
		t.Fatalf("la actual: %d %v", code, obj)
	}
	if code, obj, _ = f.send("GET", base+"/request-files/"+id+"?rev=1", "", ""); code != 200 || obj["text"] != "primero" || obj["rev"] != float64(1) {
		t.Fatalf("la anterior: %d %v", code, obj)
	}

	// Lo que no es Markdown ni imagen solo se descarga; lo binario llega en base64.
	for _, name := range []string{"dibujo.svg", "pagina.html"} {
		if x := dejar(t, f, base+"/requests/1/files", bot, `{"name":"`+name+`","text":"<svg onload=alert(1)></svg>"}`); x["kind"] != "download" {
			t.Fatalf("%s: %v", name, x)
		}
	}
	bin := dejar(t, f, base+"/requests/1/files", bot, `{"name":"captura.png","content_base64":"iVBORw0KGgo="}`)
	if code, obj, _ = f.send("GET", base+"/request-files/"+bin["id"].(string), "", ""); code != 200 || bin["kind"] != "image" || obj["content_base64"] != "iVBORw0KGgo=" {
		t.Fatalf("binario: %d %v", code, obj)
	}
	for _, malo := range []string{`{"name":"a.txt"}`, `{"name":"a.txt","text":"a","content_base64":"YQ=="}`, `{"name":"a.txt","text":""}`, `{"name":"..","text":"a"}`} {
		if code, obj, _ = f.send("POST", base+"/requests/1/files", bot, malo); code != 422 {
			t.Fatalf("%s: %d %v", malo, code, obj)
		}
	}

	// Sin poder entrar cambios no se deja nada.
	solo := f.token(t, f.ana, f.ana, authz.ProjectRead)
	if code, obj, _ = f.send("POST", base+"/requests/1/files", solo, `{"name":"no.txt","text":"a"}`); code != 403 {
		t.Fatalf("deja sin permiso: %d %v", code, obj)
	}

	// Un agente no quita lo de otro; lo que quita una persona desaparece.
	nota := dejar(t, f, base+"/requests/1/files", ana, `{"name":"nota.txt","text":"de ana"}`)
	ruta := base + "/request-files/" + nota["id"].(string)
	if code, obj, _ = f.send("DELETE", ruta, bot, ""); code != 403 {
		t.Fatalf("un agente quita lo de otro: %d %v", code, obj)
	}
	if code, obj, _ = f.send("DELETE", ruta, ana, ""); code != 204 {
		t.Fatalf("quitar lo propio: %d %v", code, obj)
	}
	if code, obj, _ = f.send("GET", ruta, ana, ""); code != 404 {
		t.Fatalf("lo quitado sigue: %d %v", code, obj)
	}
	var n int
	if err := f.pool.QueryRow(t.Context(), "SELECT count(*) FROM request_files WHERE id = $1", nota["id"]).Scan(&n); err != nil || n != 0 {
		t.Fatalf("lo que quita una persona se borra: %d %v", n, err)
	}

	// Lo que quita un agente vuelve con el mismo nombre.
	if code, obj, _ = f.send("DELETE", base+"/request-files/"+id, bot, ""); code != 204 {
		t.Fatalf("el agente quita lo suyo: %d %v", code, obj)
	}
	if got := dejados(t, f, base+"/requests/1/files", "", "files"); strings.Contains(got, "resultado.md") {
		t.Fatalf("lo quitado sigue en la lista: %q", got)
	}
	if x := dejar(t, f, base+"/requests/1/files", bot, `{"name":"resultado.md","text":"tercero"}`); x["id"] != id || x["rev"] != float64(3) {
		t.Fatalf("vuelve: %v", x)
	}
}

// En un pedido automático lo dejado sigue al crecer el pedido.
func TestLoDejadoEnUnPedidoAutomatico(t *testing.T) {
	f := setup(t)
	ana, bot, base := pedidoAPI(t, f)
	land := func(tx int64) {
		t.Helper()
		if err := f.q.UpsertTrunkRecord(t.Context(), store.UpsertTrunkRecordParams{ProjectID: f.pub.ID, Tx: tx, Parent: tx - 1, Kind: "land", Agent: "claude-a1b2c3",
			Motive: "parte", Files: 1, LandedAt: pgtype.Timestamptz{Time: time.Now(), Valid: true}}); err != nil {
			t.Fatal(err)
		}
	}
	land(1)
	if x := dejar(t, f, base+"/auto-requests/1/files", bot, `{"name":"tabla.md","text":"a"}`); x["change"] != float64(1) {
		t.Fatalf("anclado al @N: %v", x)
	}
	land(2)
	if got := dejados(t, f, base+"/auto-requests/2/files", ana, "files"); got != "tabla.md" {
		t.Fatalf("al crecer: %q", got)
	}
	code, obj, _ := f.send("GET", base+"/auto-requests", ana, "")
	list, _ := obj["requests"].([]any)
	if code != 200 || len(list) != 1 {
		t.Fatalf("los pedidos: %d %v", code, obj)
	}
	if left, _ := list[0].(map[string]any)["left"].([]any); len(left) != 1 {
		t.Fatalf("con el pedido: %v", list[0])
	}
	if code, obj, _ = f.send("POST", base+"/auto-requests/99/files", bot, `{"name":"a.txt","text":"a"}`); code != 404 {
		t.Fatalf("un @N de ningún pedido: %d %v", code, obj)
	}
}

// Lo de un proyecto privado no lo ve quien no puede ver el proyecto.
func TestLoDejadoEnUnProyectoPrivado(t *testing.T) {
	f := setup(t)
	ana, _, _ := pedidoAPI(t, f)
	const base = "/api/v1/projects/acme/cerrado"
	if code, obj, _ := f.send("POST", base+"/issues", ana, `{"title":"Interno"}`); code != 201 {
		t.Fatalf("el issue: %d %v", code, obj)
	}
	code, obj, _ := f.send("POST", base+"/requests/1/files", ana, `{"name":"a.txt","text":"secreto"}`)
	if code != 201 || obj["public"] != false || obj["note"] != "Lo ve quien puede ver el proyecto." {
		t.Fatalf("dejar: %d %v", code, obj)
	}
	id := obj["file"].(map[string]any)["id"].(string)
	ajeno, err := f.q.CreateUser(t.Context(), store.CreateUserParams{Handle: "extra", DisplayName: "Extra"})
	if err != nil {
		t.Fatal(err)
	}
	token := f.token(t, ajeno, ajeno, authz.ProjectRead, authz.ProjectLand)
	for _, quien := range []string{"", token} {
		for _, ruta := range []string{base + "/requests/1/files", base + "/request-files/" + id} {
			if code, obj, _ := f.send("GET", ruta, quien, ""); code != 404 {
				t.Fatalf("un extraño lee %s: %d %v", ruta, code, obj)
			}
		}
	}
	// Ni por la dirección de otro proyecto.
	if code, obj, _ := f.send("GET", "/api/v1/projects/acme/abierto/request-files/"+id, "", ""); code != 404 {
		t.Fatalf("por otro proyecto: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", "/api/v1/projects/acme/abierto/requests/1/files", token, `{"name":"a.txt","text":"a"}`); code != 403 {
		t.Fatalf("deja quien no escribe: %d %v", code, obj)
	}
}
