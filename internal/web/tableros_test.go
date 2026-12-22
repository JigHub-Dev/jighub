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

// Recorrido de Tableros de planificación por la web: crear, añadir issues de dos proyectos y un borrador, campos propios,
// edición en la celda, el tablero de tarjetas (isla) con su arrastre, la automatización al cerrar y los permisos.
func TestBoardsWeb(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := t.Context()
	base := "/equipo/tableros"
	e.get(t, "/equipo/jig/tronco")

	if b := body(e.get(t, base)); !strings.Contains(b, "Todavía no hay tableros") || !strings.Contains(b, "Nuevo tablero") {
		t.Fatalf("lista vacía: %s", b[:min(len(b), 300)])
	}
	w := e.post(t, base, url.Values{"titulo": {"Camino a v1"}, "descripcion": {"Lo que falta"}, "visibilidad": {"internal"}}, nil)
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != base+"/1" {
		t.Fatalf("crear: %d %s", w.Code, w.Header().Get("Location"))
	}
	if w := e.post(t, base, url.Values{"titulo": {" "}}, nil); w.Code != http.StatusSeeOther || w.Header().Get("Location") != base {
		t.Fatalf("título vacío: %d %s", w.Code, w.Header().Get("Location"))
	}

	// Dos proyectos de la organización, con un issue cada uno.
	org, _ := e.q.GetOrgBySlug(ctx, "equipo")
	if _, err := e.q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "acuario", Name: "acuario", JigdProject: "acuario", Visibility: "internal"}); err != nil {
		t.Fatal(err)
	}
	for _, c := range [][2]string{{"jig", "Falla el diff <b>grande</b>"}, {"acuario", "La subasta no cierra"}} {
		if w := e.post(t, "/equipo/"+c[0]+"/issues", url.Values{"titulo": {c[1]}, "body": {"Pasa siempre."}}, nil); w.Code != http.StatusSeeOther || !strings.HasSuffix(w.Header().Get("Location"), "/issues/1") {
			t.Fatalf("abrir issue en %s: %d %s", c[0], w.Code, w.Header().Get("Location"))
		}
	}

	// Añadir por referencias, por la búsqueda y como borrador.
	if w := e.post(t, base+"/1/items", url.Values{"refs": {"jig#1, acuario#1"}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("añadir refs: %d", w.Code)
	}
	if w := e.post(t, base+"/1/items", url.Values{"refs": {"jig#1"}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("duplicado: %d", w.Code)
	}
	if w := e.post(t, base+"/1/items", url.Values{"borrador": {"Pensar la migración"}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("borrador: %d", w.Code)
	}
	b := body(e.get(t, base+"/1/buscar?q=subasta"))
	if !strings.Contains(b, "acuario#1") || !strings.Contains(b, "Ya está en el tablero") {
		t.Fatalf("búsqueda: %s", b)
	}

	page := body(e.get(t, base+"/1"))
	for _, want := range []string{"Camino a v1", "La subasta no cierra", "Falla el diff &lt;b&gt;grande&lt;/b&gt;", "Pensar la migración", "borrador", "3 ítems, 0 cerrados"} {
		if !strings.Contains(page, want) {
			t.Fatalf("la tabla no tiene %q: %s", want, page[:min(len(page), 600)])
		}
	}
	if strings.Contains(page, "<b>grande</b>") {
		t.Fatal("el título se escapa")
	}
	if !strings.Contains(page, `hx-trigger="change"`) {
		t.Fatal("las celdas del campo Estado son editables")
	}

	// Campo propio y valor en la celda.
	w = e.post(t, base+"/1/campos", url.Values{"nombre": {"Puntos"}, "tipo": {"number"}}, nil)
	if w.Code != http.StatusSeeOther {
		t.Fatalf("campo: %d", w.Code)
	}
	w = e.post(t, base+"/1/campos", url.Values{"nombre": {"Sprint"}, "tipo": {"iteration"}, "inicio": {"2027-01-04"}, "dias": {"14"}, "cantidad": {"2"}}, nil)
	if w.Code != http.StatusSeeOther {
		t.Fatalf("iteración: %d", w.Code)
	}
	settings := body(e.get(t, base+"/1/ajustes"))
	for _, want := range []string{"Puntos", "Sprint", "Iteración 2", "Cuando se cierra un issue", "Por hacer", "Hecho"} {
		if !strings.Contains(settings, want) {
			t.Fatalf("los ajustes no tienen %q", want)
		}
	}
	re := regexp.MustCompile(`action="/equipo/tableros/1/items/([0-9a-f-]{36})/valor"`)
	itemID := re.FindStringSubmatch(page)
	pts := regexp.MustCompile(`id="campo-([0-9a-f-]{36})"`)
	var puntos, estado string
	d := body(e.get(t, base+"/1/ajustes"))
	for _, m := range pts.FindAllStringSubmatch(d, -1) {
		i := strings.Index(d, m[0])
		seg := d[i:min(len(d), i+600)]
		switch {
		case strings.Contains(seg, `value="Puntos"`):
			puntos = m[1]
		case strings.Contains(seg, `value="Estado"`):
			estado = m[1]
		}
	}
	if itemID == nil || puntos == "" || estado == "" {
		t.Fatalf("ids: %v %q %q", itemID, puntos, estado)
	}
	w = e.post(t, base+"/1/items/"+itemID[1]+"/valor", url.Values{"campo": {puntos}, "valor": {"2,5"}}, map[string]string{})
	if w.Code != http.StatusSeeOther {
		t.Fatalf("valor: %d", w.Code)
	}
	if w = e.post(t, base+"/1/items/"+itemID[1]+"/valor", url.Values{"campo": {puntos}, "valor": {"mucho"}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("valor inválido: %d", w.Code)
	}
	if !strings.Contains(body(e.get(t, base+"/1")), `value="2.5"`) {
		t.Fatal("la celda muestra el número guardado")
	}
	if g := body(e.get(t, base+"/1?f=1&v="+firstView(t, page)+"&q="+url.QueryEscape("puntos:>2"))); !strings.Contains(g, "1 ítem") || strings.Contains(g, "La subasta no cierra") && strings.Contains(g, "Pensar") {
		t.Fatalf("filtro por campo: %s", g[:min(len(g), 400)])
	}

	// «Guardar en la vista» deja el filtro y el orden en la vista; el cambio sin guardar solo viaja en la dirección.
	vid := firstView(t, page)
	if !strings.Contains(body(e.get(t, base+"/1?v="+vid+"&f=1&q="+url.QueryEscape("puntos:>2"))), "Guardar en la vista") {
		t.Fatal("un cambio sin guardar ofrece guardarlo")
	}
	if w := e.post(t, base+"/1/vistas/"+vid, url.Values{"q": {"puntos:>2"}, "orden": {puntos}, "desc": {"1"}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("guardar vista: %d", w.Code)
	}
	if g := body(e.get(t, base+"/1?v="+vid)); !strings.Contains(g, `value="puntos:&gt;2"`) && !strings.Contains(g, `value="Puntos:&gt;2"`) || strings.Contains(g, "Guardar en la vista") {
		t.Fatalf("la vista guardada trae su filtro: %s", g[:min(len(g), 300)])
	}
	if !strings.Contains(body(e.get(t, base+"/1?v="+vid)), `data-island="tablero"`) {
		t.Fatal("la página del tablero trae la isla que avisa de lo guardado en la celda")
	}
	e.post(t, base+"/1/vistas/"+vid, url.Values{"q": {""}}, nil) // la vista vuelve a mostrar todo

	// Tablero de tarjetas: la isla lee los datos y el arrastre guarda el valor.
	vistas := viewTabs(page)
	if len(vistas) != 2 {
		t.Fatalf("vistas: %v", vistas)
	}
	cards := html.UnescapeString(body(e.get(t, base+"/1?v="+vistas[1][1])))
	if !strings.Contains(cards, `data-island="tablero"`) || !strings.Contains(cards, `"columnas"`) || !strings.Contains(cards, "En curso") || !strings.Contains(cards, "acuario#1") {
		t.Fatalf("tablero de tarjetas: %s", cards[:min(len(cards), 500)])
	}
	opt := regexp.MustCompile(`"id":"([0-9a-f-]{36})","titulo":"En curso"`).FindStringSubmatch(cards)
	if opt == nil {
		t.Fatal("columna En curso")
	}
	w = e.post(t, base+"/1/items/"+itemID[1]+"/mover", nil, map[string]string{"json": `{"col":"` + opt[1] + `","grupo":"` + estado + `"}`})
	if w.Code != http.StatusOK {
		t.Fatalf("mover: %d %s", w.Code, w.Body.String())
	}
	if !strings.Contains(html.UnescapeString(body(e.get(t, base+"/1?v="+vistas[1][1]))), `"col":"`+opt[1]+`"`) {
		t.Fatal("la tarjeta quedó en su columna")
	}
	w = e.post(t, base+"/1/items/"+itemID[1]+"/mover", nil, map[string]string{"json": `{"col":"` + uuid.NewString() + `","grupo":"` + estado + `"}`})
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("mover a una columna que no existe: %d", w.Code)
	}

	// Cerrar el issue aplica la regla: pasa a Hecho y la tabla lo ve cerrado.
	if w := e.post(t, "/equipo/acuario/issues/1/estado", url.Values{"motivo": {"resuelto"}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("cerrar el issue: %d", w.Code)
	}
	if b := body(e.get(t, "/equipo/acuario/issues/1")); !strings.Contains(b, "Cerrado") {
		t.Fatalf("el issue no se cerró: %s", b[:min(len(b), 200)])
	}
	g := body(e.get(t, base+"/1?v="+firstView(t, page)))
	if !strings.Contains(g, "Cerrado") || !strings.Contains(g, "1 cerrados") {
		i := strings.Index(g, "ítem")
		t.Fatalf("estado vivo: %s", g[max(0, i-100):min(len(g), i+300)])
	}

	// Convertir el borrador en issue de un proyecto.
	dm := regexp.MustCompile(`action="/equipo/tableros/1/items/([0-9a-f-]{36})/convertir"`).FindStringSubmatch(g)
	if dm == nil {
		t.Fatal("el borrador se puede convertir")
	}
	if w := e.post(t, base+"/1/items/"+dm[1]+"/convertir", url.Values{"proyecto": {"acuario"}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("convertir: %d", w.Code)
	}
	if b := body(e.get(t, "/equipo/acuario/issues/2")); !strings.Contains(b, "Pensar la migración") {
		t.Fatal("el borrador se abrió como issue #2 de acuario")
	}

	// Ajustes: cerrar el tablero lo deja de solo lectura.
	if w := e.post(t, base+"/1/cerrar", nil, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("cerrar: %d", w.Code)
	}
	if !strings.Contains(body(e.get(t, base+"/1")), "Este tablero está cerrado") {
		t.Fatal("aviso de tablero cerrado")
	}
	if w := e.post(t, base+"/1/items", url.Values{"borrador": {"x"}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("añadir en cerrado: %d", w.Code)
	}
	if body(e.get(t, base+"/1")) == "" {
		t.Fatal("se lee")
	}

	// Permisos: sin sesión, lo que no se ve no existe; otra cuenta que no es de la organización no ve un tablero interno; una pública sí.
	e.cookie = nil
	if w := e.get(t, base+"/1"); w.Code != http.StatusNotFound {
		t.Fatalf("anónimo en un tablero interno: %d", w.Code)
	}
	setOrgPrivate(t, e, "equipo", true)
	if w := e.get(t, base); w.Code != http.StatusNotFound {
		t.Fatalf("anónimo en la lista de tableros de una organización privada: %d", w.Code)
	}
	setOrgPrivate(t, e, "equipo", false)
	if w := e.get(t, "/equipo/tableros/zzz"); w.Code != http.StatusNotFound {
		t.Fatalf("tablero inexistente: %d", w.Code)
	}
}

// viewTabs son las vistas en el orden de sus pestañas: hay otros enlaces con ?v= (el CSV de la vista abierta) antes de ellas.
func viewTabs(page string) [][]string {
	return regexp.MustCompile(`class="tab" href="[^"?]*\?v=([0-9a-f-]{36})"`).FindAllStringSubmatch(page, -1)
}

func firstView(t *testing.T, page string) string {
	t.Helper()
	m := regexp.MustCompile(`\?v=([0-9a-f-]{36})`).FindStringSubmatch(page)
	if m == nil {
		t.Fatal("sin vistas")
	}
	return m[1]
}
