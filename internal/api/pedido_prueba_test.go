package api_test

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/authz"
	"jighub/internal/store"
)

// captura es el cuerpo que deja una imagen de verdad de un solo color.
func captura(t *testing.T, name string, c color.RGBA) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	for x := range 2 {
		for y := range 2 {
			img.SetRGBA(x, y, c)
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return `{"name":"` + name + `","content_base64":"` + base64.StdEncoding.EncodeToString(b.Bytes()) + `"}`
}

// entra apunta en el tronco del proyecto el @tx de un agente; con issue, además, que lo arregla.
func entra(t *testing.T, f *fixture, project uuid.UUID, tx int64, issue int) {
	t.Helper()
	if err := f.q.UpsertTrunkRecord(t.Context(), store.UpsertTrunkRecordParams{ProjectID: project, Tx: tx, Parent: tx - 1, Kind: "land",
		Agent: "claude-a1b2c3", Motive: "parte", Files: 1, LandedAt: pgtype.Timestamptz{Time: time.Now(), Valid: true}}); err != nil {
		t.Fatal(err)
	}
	if issue == 0 {
		return
	}
	if _, err := f.pool.Exec(t.Context(), "INSERT INTO issue_land_links (project_id, issue_project_id, issue_number, tx, rel) VALUES ($1, $1, $2, $3, 'fixes')",
		project, issue, tx); err != nil {
		t.Fatal(err)
	}
}

// prueba lee la prueba de ruta.
func prueba(t *testing.T, f *fixture, ruta, token string) map[string]any {
	t.Helper()
	code, obj, _ := f.send("GET", ruta, token, "")
	if code != 200 {
		t.Fatalf("leer %s: %d %v", ruta, code, obj)
	}
	return obj
}

// comoJSON escribe un trozo de la respuesta para compararlo de una vez: distingue una lista vacía de una que no va.
func comoJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// La escribe quien puede entrar cambios, la lee quien lee el proyecto y queda desactualizada cuando el pedido crece.
func TestPruebaDeUnPedido(t *testing.T) {
	f := setup(t)
	ana, bot, base := pedidoAPI(t, f)
	if code, obj, _ := f.send("POST", base+"/issues", ana, `{"title":"Que se pueda exportar"}`); code != 201 {
		t.Fatalf("el issue: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", base+"/issues/1/plan", bot, `{"tasks":[{"id":"a","title":"El archivo"},{"id":"b","title":"El botón"}]}`); code != 201 {
		t.Fatalf("el plan: %d %v", code, obj)
	}
	entra(t, f, f.pub.ID, 1, 2)
	ruta := base + "/requests/1/proof"
	if got := comoJSON(prueba(t, f, ruta, "")); got != `{"state":"none"}` {
		t.Fatalf("sin prueba: %s", got)
	}
	antes := dejar(t, f, base+"/requests/1/files", bot, captura(t, "antes.png", color.RGBA{R: 255, A: 255}))
	dejar(t, f, base+"/requests/1/files", bot, captura(t, "despues.png", color.RGBA{B: 255, A: 255}))
	dejar(t, f, base+"/requests/1/files", bot, `{"name":"falso.png","text":"<html></html>"}`)

	once := strings.Repeat(`{"after":"despues.png"},`, 10) + `{"after":"despues.png"}`
	for name, body := range map[string]string{
		"sin qué cambia":      `{}`,
		"qué cambia largo":    `{"what":"` + strings.Repeat("a", 4001) + `"}`,
		"enlace que no es":    `{"what":"a","try_url":"javascript:alert(1)"}`,
		"enlace con clave":    `{"what":"a","try_url":"https://ana:clave@example.com/"}`,
		"captura que no está": `{"what":"a","shots":[{"after":"no-esta.png"}]}`,
		"no es una imagen":    `{"what":"a","shots":[{"after":"falso.png"}]}`,
		"sin el después":      `{"what":"a","shots":[{"before":"antes.png"}]}`,
		"once capturas":       `{"what":"a","shots":[` + once + `]}`,
		"un @N ajeno":         `{"what":"a","changes":[99]}`,
	} {
		if code, obj, _ := f.send("POST", ruta, bot, body); code != 422 {
			t.Fatalf("%s: %d %v", name, code, obj)
		}
	}

	solo := f.token(t, f.ana, f.ana, authz.ProjectRead)
	if code, obj, _ := f.send("POST", ruta, solo, `{"what":"a"}`); code != 403 {
		t.Fatalf("escribe sin permiso: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", ruta, "", `{"what":"a"}`); code != 401 {
		t.Fatalf("escribe sin entrar: %d %v", code, obj)
	}
	if got := comoJSON(prueba(t, f, ruta, "")); got != `{"state":"none"}` {
		t.Fatalf("algo quedó escrito: %s", got)
	}

	code, obj, _ := f.send("POST", ruta, bot, `{"what":"El botón baja un CSV","try_url":"https://prueba.example.com/x",`+
		`"shots":[{"caption":"Lista","before":"antes.png","after":"despues.png"},{"caption":"Nuevo","after":"despues.png"}]}`)
	if code != 200 || obj["state"] != "current" || obj["rev"] != float64(1) || obj["by"] != "claude-ana" || obj["agent"] != true ||
		obj["what"] != "El botón baja un CSV" || obj["try_url"] != "https://prueba.example.com/x" || obj["at"] == nil {
		t.Fatalf("probar: %d %v", code, obj)
	}
	if got := comoJSON([]any{obj["changes"], obj["missing"], obj["reverted"]}); got != `[[1],[],[]]` {
		t.Fatalf("lo que cubre: %s", got)
	}
	shots, _ := obj["shots"].([]any)
	if len(shots) != 2 {
		t.Fatalf("las capturas: %v", obj["shots"])
	}
	pair, added := shots[0].(map[string]any), shots[1].(map[string]any)
	before, _ := pair["before"].(map[string]any)
	if pair["caption"] != "Lista" || pair["same"] != false || before == nil || before["name"] != "antes.png" || before["rev"] != float64(1) ||
		!strings.HasSuffix(before["url"].(string), "/acme/abierto/pedido-archivo/"+antes["id"].(string)+"?rev=1") {
		t.Fatalf("el par: %v", pair)
	}
	if _, has := added["before"]; has || added["after"] == nil {
		t.Fatalf("algo nuevo no lleva antes: %v", added)
	}

	// Una captura quitada sigue en la prueba, avisada y sin dirección.
	if code, obj, _ = f.send("DELETE", base+"/request-files/"+antes["id"].(string), bot, ""); code != 204 {
		t.Fatalf("quitar la captura: %d %v", code, obj)
	}
	pair = prueba(t, f, ruta, "")["shots"].([]any)[0].(map[string]any)
	gone, kept := pair["before"].(map[string]any), pair["after"].(map[string]any)
	if _, has := gone["url"]; has || gone["gone"] != true || gone["name"] != "antes.png" || kept["url"] == nil || kept["gone"] != nil {
		t.Fatalf("la quitada: %v", pair)
	}

	entra(t, f, f.pub.ID, 2, 3)
	got := prueba(t, f, ruta, "")
	if got["state"] != "outdated" || comoJSON(got["missing"]) != `[2]` {
		t.Fatalf("al crecer el pedido: %v", got)
	}
	code, obj, _ = f.send("POST", ruta, ana, `{"what":"Con todo"}`)
	if code != 200 || obj["state"] != "current" || obj["rev"] != float64(2) || obj["agent"] != false ||
		comoJSON([]any{obj["changes"], obj["shots"]}) != `[[1,2],[]]` {
		t.Fatalf("otra vez: %d %v", code, obj)
	}

	if code, obj, _ = f.send("DELETE", ruta, solo, ""); code != 403 {
		t.Fatalf("quita sin permiso: %d %v", code, obj)
	}
	if code, obj, _ = f.send("DELETE", ruta, bot, ""); code != 403 {
		t.Fatalf("un agente quita la de otro: %d %v", code, obj)
	}
	if code, obj, _ = f.send("DELETE", ruta, ana, ""); code != 204 {
		t.Fatalf("quitar la propia: %d %v", code, obj)
	}
	if got := comoJSON(prueba(t, f, ruta, ana)); got != `{"state":"none"}` {
		t.Fatalf("tras quitarla: %s", got)
	}
}

// En un pedido automático la prueba sigue al pedido cuando crece.
func TestPruebaDeUnPedidoAutomatico(t *testing.T) {
	f := setup(t)
	ana, bot, base := pedidoAPI(t, f)
	entra(t, f, f.pub.ID, 1, 0)
	code, obj, _ := f.send("POST", base+"/auto-requests/1/proof", bot, `{"what":"Ya exporta"}`)
	if code != 200 || obj["state"] != "current" || comoJSON(obj["changes"]) != `[1]` {
		t.Fatalf("probar: %d %v", code, obj)
	}
	entra(t, f, f.pub.ID, 2, 0)
	got := prueba(t, f, base+"/auto-requests/2/proof", ana)
	if got["state"] != "outdated" || comoJSON([]any{got["changes"], got["missing"]}) != `[[1],[2]]` {
		t.Fatalf("al crecer: %v", got)
	}
	if code, obj, _ = f.send("POST", base+"/auto-requests/99/proof", bot, `{"what":"a"}`); code != 404 {
		t.Fatalf("un @N de ningún pedido: %d %v", code, obj)
	}
	if code, obj, _ = f.send("DELETE", base+"/auto-requests/2/proof", bot, ""); code != 204 {
		t.Fatalf("el agente quita la suya: %d %v", code, obj)
	}
	if got := comoJSON(prueba(t, f, base+"/auto-requests/1/proof", "")); got != `{"state":"none"}` {
		t.Fatalf("tras quitarla: %s", got)
	}
}

// La de un proyecto privado no la ve ni la toca quien no puede ver el proyecto.
func TestPruebaDeUnProyectoPrivado(t *testing.T) {
	f := setup(t)
	ana, _, _ := pedidoAPI(t, f)
	const base = "/api/v1/projects/acme/cerrado"
	const ruta = base + "/requests/1/proof"
	if code, obj, _ := f.send("POST", base+"/issues", ana, `{"title":"Interno"}`); code != 201 {
		t.Fatalf("el issue: %d %v", code, obj)
	}
	entra(t, f, f.priv.ID, 1, 1)
	if code, obj, _ := f.send("POST", ruta, ana, `{"what":"interno"}`); code != 200 {
		t.Fatalf("probar: %d %v", code, obj)
	}
	extra, err := f.q.CreateUser(t.Context(), store.CreateUserParams{Handle: "extra", DisplayName: "Extra"})
	if err != nil {
		t.Fatal(err)
	}
	ajeno := f.token(t, extra, extra, authz.ProjectRead, authz.ProjectLand)
	for _, x := range []struct{ method, token, body string }{
		{"GET", "", ""}, {"GET", ajeno, ""}, {"POST", ajeno, `{"what":"a"}`}, {"DELETE", ajeno, ""},
	} {
		if code, obj, _ := f.send(x.method, ruta, x.token, x.body); code != 404 {
			t.Fatalf("un extraño, %s: %d %v", x.method, code, obj)
		}
	}
	if code, obj, _ := f.send("POST", "/api/v1/projects/acme/abierto/requests/1/proof", ajeno, `{"what":"a"}`); code != 403 {
		t.Fatalf("escribe quien solo lee el público: %d %v", code, obj)
	}
	if got := prueba(t, f, ruta, ana); got["state"] != "current" || got["rev"] != float64(1) {
		t.Fatalf("sigue como estaba: %v", got)
	}
}
