package web_test

import (
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/store"
)

// Tableros avanzados por la web: reordenar tarjetas con un ancla, la hoja de ruta con su línea de tiempo y «Mis ítems».
func TestBoardsAdvancedWeb(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := t.Context()
	base := "/equipo/tableros"
	e.get(t, "/equipo/jig/tronco")
	if w := e.post(t, base, url.Values{"titulo": {"Camino a v1"}, "visibilidad": {"internal"}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("crear: %d", w.Code)
	}
	org, _ := e.q.GetOrgBySlug(ctx, "equipo")
	if _, err := e.q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "acuario", Name: "acuario", JigdProject: "acuario", Visibility: "internal"}); err != nil {
		t.Fatal(err)
	}
	for _, c := range [][2]string{{"jig", "Falla el diff"}, {"acuario", "La subasta no cierra"}, {"acuario", "Pujas duplicadas"}} {
		if w := e.post(t, "/equipo/"+c[0]+"/issues", url.Values{"titulo": {c[1]}, "body": {"Pasa siempre."}}, nil); w.Code != http.StatusSeeOther {
			t.Fatalf("abrir issue: %d", w.Code)
		}
	}
	if w := e.post(t, base+"/1/items", url.Values{"refs": {"jig#1, acuario#1, acuario#2"}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("añadir: %d", w.Code)
	}
	page := body(e.get(t, base+"/1"))
	var items []string
	seen := map[string]bool{}
	for _, m := range regexp.MustCompile(`action="/equipo/tableros/1/items/([0-9a-f-]{36})/valor"`).FindAllStringSubmatch(page, -1) {
		if !seen[m[1]] {
			seen[m[1]] = true
			items = append(items, m[1])
		}
	}
	if len(items) != 3 {
		t.Fatalf("ítems en la tabla: %v", items)
	}
	vistas := regexp.MustCompile(`class="tab" href="[^"]*\?v=([0-9a-f-]{36})"`).FindAllStringSubmatch(page, -1) // solo las pestañas: «Descargar CSV» también lleva ?v=
	if len(vistas) < 2 {
		t.Fatalf("vistas: %v", vistas)
	}
	cards := base + "/1?v=" + vistas[1][1]
	refs := func() string {
		var out []string
		for _, m := range regexp.MustCompile(`"ref":"([^"]+)"`).FindAllStringSubmatch(html.UnescapeString(body(e.get(t, cards))), -1) {
			out = append(out, m[1])
		}
		return strings.Join(out, ",")
	}
	if got := refs(); got != "jig#1,acuario#1,acuario#2" {
		t.Fatalf("orden al añadir: %s", got)
	}
	if b := html.UnescapeString(body(e.get(t, cards))); !strings.Contains(b, `"ordena":true`) {
		t.Fatal("la isla sabe que puede reordenar")
	}
	move := func(item, json string) *httptestResp {
		w := e.post(t, base+"/1/items/"+item+"/mover", nil, map[string]string{"json": json})
		return &httptestResp{Code: w.Code, Body: w.Body.String()}
	}
	// La última tarjeta antes de la primera, sin cambiar de columna (no se manda «col»).
	if r := move(items[2], `{"antes":"`+items[0]+`"}`); r.Code != http.StatusOK {
		t.Fatalf("antes: %d %s", r.Code, r.Body)
	}
	if got := refs(); got != "acuario#2,jig#1,acuario#1" {
		t.Fatalf("tras mover antes: %s", got)
	}
	if r := move(items[2], `{"despues":"`+items[1]+`"}`); r.Code != http.StatusOK {
		t.Fatalf("después: %d %s", r.Code, r.Body)
	}
	if got := refs(); got != "jig#1,acuario#1,acuario#2" {
		t.Fatalf("tras mover después: %s", got)
	}
	// Un ancla que ya no existe no falla; uno mal escrito sí.
	if r := move(items[0], `{"antes":"`+uuid.NewString()+`"}`); r.Code != http.StatusOK {
		t.Fatalf("ancla perdida: %d %s", r.Code, r.Body)
	}
	if got := refs(); got != "jig#1,acuario#1,acuario#2" {
		t.Fatalf("el ancla perdida no mueve: %s", got)
	}
	if r := move(items[0], `{"antes":"zzz"}`); r.Code != http.StatusUnprocessableEntity {
		t.Fatalf("ancla mal escrita: %d", r.Code)
	}
	if r := move(items[0], `{"antes":"`+items[0]+`"}`); r.Code != http.StatusUnprocessableEntity {
		t.Fatalf("ancla igual al ítem: %d", r.Code)
	}
	// La tabla en «Orden manual» sigue el mismo orden.
	move(items[2], `{"antes":"`+items[0]+`"}`)
	tabla := body(e.get(t, base+"/1?v="+vistas[0][1]))
	if i, j := strings.Index(tabla, "Pujas duplicadas"), strings.Index(tabla, "Falla el diff"); i < 0 || j < 0 || i > j {
		t.Fatalf("la tabla manual debe poner «Pujas duplicadas» antes: %d %d", i, j)
	}

	// Hoja de ruta: una iteración y un campo de fecha dan barras y hitos; las listas dicen lo mismo.
	if w := e.post(t, base+"/1/campos", url.Values{"nombre": {"Sprint"}, "tipo": {"iteration"}, "inicio": {"2027-01-04"}, "dias": {"14"}, "cantidad": {"2"}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("iteración: %d", w.Code)
	}
	if w := e.post(t, base+"/1/campos", url.Values{"nombre": {"Entrega"}, "tipo": {"date"}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("fecha: %d", w.Code)
	}
	w := e.post(t, base+"/1/vistas", url.Values{"nombre": {"Ruta"}, "tipo": {"roadmap"}}, nil)
	if w.Code != http.StatusSeeOther {
		t.Fatalf("vista: %d", w.Code)
	}
	road := w.Header().Get("Location")
	rp := body(e.get(t, road))
	for _, want := range []string{"Línea de tiempo", "tb-tl-tabla", `aria-hidden="true"`, "Iteración 1", "Iteración 2", "Escala: semanas", "Fecha de cada ítem", "Fecha: Entrega"} {
		if !strings.Contains(rp, want) {
			t.Fatalf("la hoja de ruta no tiene %q: %s", want, rp[:min(len(rp), 500)])
		}
	}
	if strings.Contains(rp, "style=") {
		t.Fatal("la política de seguridad no admite estilos en línea")
	}
	if !strings.Contains(body(e.get(t, road+"&f=1&escala=months")), "tb-tl-meses") {
		t.Fatal("la escala por meses se aplica")
	}
	if !strings.Contains(body(e.get(t, road+"&f=1&escala=months")), "Guardar en la vista") {
		t.Fatal("cambiar la escala ofrece guardarla")
	}
	if w := e.post(t, base+"/1/vistas/"+regexp.MustCompile(`v=([0-9a-f-]{36})`).FindStringSubmatch(road)[1], url.Values{"escala": {"años"}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("escala inválida: %d", w.Code)
	}

	// Mis ítems: sin sesión no hay botón; con sesión, sin asignaciones, la lista dice que no hay nada.
	mios := body(e.get(t, base+"/1?v="+vistas[0][1]+"&mios=1"))
	if !strings.Contains(mios, "No tienes ítems en este tablero") || !strings.Contains(mios, "Ver todos los ítems") || !strings.Contains(mios, "Solo los ítems asignados a ti") {
		t.Fatalf("mis ítems: %s", mios[:min(len(mios), 600)])
	}
	if b := body(e.get(t, base+"/1?v="+vistas[0][1]+"&f=1&q="+url.QueryEscape("asignado:yo"))); !strings.Contains(b, "Ningún ítem coincide") || !strings.Contains(b, `value="asignado:yo"`) {
		t.Fatalf("asignado:yo conserva lo escrito y no encuentra nada: %s", b[:min(len(b), 400)])
	}
	if !strings.Contains(body(e.get(t, base+"/1?v="+vistas[0][1])), "Ver mis ítems") {
		t.Fatal("el botón «Ver mis ítems» está para quien tiene sesión")
	}
	// Renombrar una vista en los ajustes conserva la escala y el campo de hitos de la hoja de ruta.
	roadID := regexp.MustCompile(`v=([0-9a-f-]{36})`).FindStringSubmatch(road)[1]
	if w := e.post(t, base+"/1/vistas/"+roadID, url.Values{"escala": {"months"}, "fechas": {"ninguno"}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("guardar escala: %d", w.Code)
	}
	ajustes := body(e.get(t, base+"/1/ajustes"))
	if !strings.Contains(ajustes, `name="escala" value="months"`) || !strings.Contains(ajustes, `name="fechas" value="ninguno"`) {
		t.Fatal("el formulario de renombrar reenvía la escala y el campo de hitos")
	}
	// El tablero de tarjetas viaja en un atributo: htmx quita los <script> de lo que trae al navegar.
	if b := body(e.get(t, cards)); !strings.Contains(b, "data-datos=") || strings.Contains(b, `type="application/json"`) {
		t.Fatal("los datos de la isla van en data-datos")
	}
	// Agrupar por asignado no rompe una página sin asignados.
	if b := body(e.get(t, base+"/1?v="+vistas[0][1]+"&f=1&agrupar=asignados")); !strings.Contains(b, "Sin asignar") || !strings.Contains(b, "abiertos") {
		t.Fatalf("agrupar por asignado: %s", b[:min(len(b), 400)])
	}
}

// httptestResp es lo que la prueba necesita de una respuesta.
type httptestResp struct {
	Code int
	Body string
}
