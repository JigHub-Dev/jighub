package web_test

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"jighub/internal/accounts"
	"jighub/internal/auth"
	"jighub/internal/authz"
	"jighub/internal/config"
	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/jigdtest"
	"jighub/internal/store"
	"jighub/internal/tokens"
	"jighub/internal/web"
)

// La web y la API dan el mismo autor de cada línea (en el archivo, en su historia y en «por qué»), lo seguido se calcula una sola vez para las dos, y a quien no es miembro
// le sale tapado aunque lo haya calculado un miembro.
func TestLaWebYLaAPIDanElMismoAutorYLoCalculanUnaVez(t *testing.T) {
	const clave = "AKIA" + "Q7RXM2PL9KD4WZTN"
	const suma = "func sumaDeLosImportes(lista []int) (total int) {\n\tfor _, importe := range lista { total += importe }\n\treturn total\n}\n"
	const queda = "package demo\n\nconst queda = 1\n"
	b := func(iva, resto string) map[string]string {
		return map[string]string{"a.go": queda, "b.go": "package demo\n\nconst iva = " + iva + "\n" + resto}
	}
	jd := jigdtest.Start(t)
	jd.Create("demo", map[string]string{"README.md": "# demo\n"})
	// En c.go la reversión devuelve una línea que se había quitado entera.
	lista := func(motive, c string) uint64 { return jd.Land("demo", "", motive, map[string]string{"c.go": c}) }
	lista("empieza la lista", "uno\ntres\n")
	added := lista("añade el dos", "uno\nconst dos = 2\ntres\n")
	dropped := lista("quita el dos", "uno\ntres\n")
	var back struct{ Tx uint64 }
	if err := json.Unmarshal(jd.Call("revert", map[string]any{"project": "demo", "tx": dropped, "motive": "hacía falta", "agent": "leo"}), &back); err != nil || back.Tx == 0 {
		t.Fatalf("revertir @%d: %v", dropped, err)
	}
	wrote := jd.Land("demo", "", "escribe la suma con "+clave, map[string]string{"a.go": queda + "\n" + suma, "b.go": "package demo\n"})
	priced := jd.Land("demo", "", "pone el iva", map[string]string{"a.go": queda + "\n" + suma, "b.go": "package demo\n\nconst iva = 19\n"})
	moved := jd.Land("demo", "", "muda la suma", b("19", "\n"+suma))
	broke := jd.Land("demo", "", "baja el iva", b("5", "\n"+suma))
	var last struct{ Tx uint64 } // el último que cambia b.go
	if err := json.Unmarshal(jd.Call("revert", map[string]any{"project": "demo", "tx": broke, "motive": "mejor no", "agent": "leo"}), &last); err != nil || last.Tx == 0 {
		t.Fatalf("revertir @%d: %v", broke, err)
	}
	sock, asked := espiaPeticiones(t, jd.Socket, "blame")

	pool := dbtest.Pool(t)
	ctx := context.Background()
	cfg := config.Config{Mode: config.ModeSingle, BaseURL: "http://localhost:8080", OrgSlug: "equipo", OrgName: "Equipo", SyncAll: true, DataDir: t.TempDir()}
	arrancar := func() *web.Server {
		t.Helper()
		srv, err := web.New(ctx, cfg, pool, jigd.New(sock))
		if err != nil {
			t.Fatal(err)
		}
		srv.Bootstrap(ctx)
		return srv
	}
	srv := arrancar()
	q := store.New(pool)
	svc, _ := auth.New(pool, q, cfg.BaseURL, false)
	e := &env{srv: srv, h: srv.Handler(), service: svc, q: q, pl: pool}
	e.login(t)

	token := func(handle string) string {
		t.Helper()
		u, err := q.GetUserByHandle(ctx, handle)
		if err != nil {
			u, err = q.CreateUser(ctx, store.CreateUserParams{Handle: handle, DisplayName: handle})
		}
		if err != nil {
			t.Fatal(err)
		}
		raw, _, err := tokens.New(pool, authz.New(q)).Create(ctx, accounts.Caller{Actor: authz.ActorOf(u), IP: "203.0.113.1"},
			tokens.CreateInput{Owner: u, Name: "lee", Permissions: []authz.Action{authz.ProjectRead}})
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	member := token("ana")

	// api da los autores de b.go y el motivo de quien escribió la suma; at queda con el @N que la API dice haber mirado.
	var at uint64
	api := func(raw string) ([]uint64, string) {
		t.Helper()
		r := httptest.NewRequest(http.MethodGet, "http://localhost:8080/api/v1/projects/equipo/demo/blame?path=b.go", nil)
		r.Header.Set("Authorization", "Bearer "+raw)
		w := httptest.NewRecorder()
		e.h.ServeHTTP(w, r)
		var out struct {
			Tx      uint64
			Partial bool
			Ranges  []struct {
				Tx     uint64
				Motive string
			}
		}
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &out) != nil || out.Partial {
			t.Fatalf("la API: %d %s", w.Code, w.Body.String())
		}
		at = out.Tx
		txs, motive := map[uint64]bool{}, ""
		for _, rg := range out.Ranges {
			txs[rg.Tx] = true
			if rg.Tx == wrote {
				motive = rg.Motive
			}
		}
		return slices.Sorted(maps.Keys(txs)), motive
	}
	column := regexp.MustCompile(`class="bl-n" href="/equipo/demo/cambio/(\d+)"`)
	page := func() []uint64 {
		t.Helper()
		html := body(e.get(t, "/equipo/demo/archivo/b.go"))
		mustContain(t, "la web", html, `class="bl-salto"`, ">↶</span>")
		txs := map[uint64]bool{}
		for _, m := range column.FindAllStringSubmatch(html, -1) {
			n, _ := strconv.ParseUint(m[1], 10, 64)
			txs[n] = true
		}
		return slices.Sorted(maps.Keys(txs))
	}
	same := func(what string, web, api []uint64) {
		t.Helper()
		if !slices.Equal(web, api) || !slices.Contains(api, wrote) || !slices.Contains(api, priced) || slices.Contains(api, broke) {
			t.Errorf("%s: la web da %v y la API %v (suma @%d, iva @%d, mudanza @%d, roto @%d)", what, web, api, wrote, priced, moved, broke)
		}
	}

	web1 := page()
	before := len(asked())
	api1, motive := api(member)
	if got := len(asked()) - before; got > 1 {
		t.Errorf("la API volvió a calcular lo que la web ya había seguido: %d peticiones de autoría", got)
	}
	same("primero la web", web1, api1)
	if !strings.Contains(motive, clave) {
		t.Errorf("un miembro ve el motivo entero: %q", motive)
	}

	// Cambió otro archivo después: la punta es otra, pero b.go es el mismo. La API le pide a jig la misma versión que la web y
	// lo seguido no se vuelve a calcular.
	other := func(text string) uint64 {
		return jd.Land("demo", "", "toca el léeme", map[string]string{"README.md": "# demo\n\n" + text + "\n"})
	}
	tip := other("uno")
	before = len(asked())
	api3, _ := api(member)
	if got := asked()[before:]; !slices.Equal(got, []uint64{last.Tx}) || at != tip {
		t.Errorf("tras cambiar otro archivo la API pide la autoría de %v (se esperaba solo @%d) y dice mirar @%d (la punta es @%d)", got, last.Tx, at, tip)
	}
	same("cambió otro archivo", web1, api3)

	e.h = arrancar().Handler() // memoria nueva
	before = len(asked())
	api2, _ := api(member)
	if got := len(asked()) - before; got < 2 {
		t.Fatalf("tras reiniciar la API no calculó nada (%d): la prueba no mide lo guardado", got)
	}
	other("dos") // la API lo siguió antes de este cambio y la web lo pide después
	before = len(asked())
	web2 := page()
	if got := len(asked()) - before; got != 0 {
		t.Errorf("la web volvió a calcular lo que la API ya había seguido: %d peticiones de autoría", got)
	}
	same("primero la API", web2, api2)

	p, err := q.GetProject(ctx, store.GetProjectParams{OrgID: orgID(t, e), Slug: "demo"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := q.SetProjectVisibility(ctx, store.SetProjectVisibilityParams{ID: p.ID, Visibility: "public"}); err != nil {
		t.Fatal(err)
	}
	if _, motive := api(token("eve")); motive == "" || strings.Contains(motive, clave) {
		t.Errorf("quien no es miembro recibe la clave tapada: %q", motive)
	}
	if _, motive := api(member); !strings.Contains(motive, clave) {
		t.Errorf("después, el miembro sigue viendo el motivo entero: %q", motive)
	}

	// Lo devuelto por una reversión no nació en ella: la historia de unas líneas y «por qué» dicen en la web lo que en la API.
	read := func(path string, out any) {
		t.Helper()
		r := httptest.NewRequest(http.MethodGet, "http://localhost:8080/api/v1/projects/equipo/demo/"+path, nil)
		r.Header.Set("Authorization", "Bearer "+member)
		w := httptest.NewRecorder()
		e.h.ServeHTTP(w, r)
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), out) != nil {
			t.Fatalf("la API, %s: %d %s", path, w.Code, w.Body.String())
		}
	}
	var hist struct {
		Why  string
		Next *struct {
			Ref         uint64
			Path, Lines string
		}
		Changes []struct {
			Tx             uint64
			Born           bool
			RevertedChange *uint64 `json:"reverted_change"`
		}
	}
	read("line-history?path=c.go&lines=2", &hist)
	if n := len(hist.Changes); n == 0 || hist.Changes[n-1].Tx != back.Tx || hist.Changes[n-1].Born || hist.Changes[n-1].RevertedChange == nil ||
		*hist.Changes[n-1].RevertedChange != dropped || hist.Next == nil || hist.Next.Ref != added || hist.Next.Lines != "2-2" {
		t.Fatalf("la historia de la línea en la API: %+v (añadida @%d, quitada @%d, devuelta @%d)", hist, added, dropped, back.Tx)
	}
	const lines = "/equipo/demo/historia-lineas/c.go?l=2"
	html := body(e.get(t, lines))
	mustContain(t, "la historia de la línea en la web", html, hist.Why, `href="/equipo/demo/historia-lineas/@`+strconv.FormatUint(added, 10)+`/c.go?l=2-2"`)
	if strings.Contains(html, "Aquí se escribieron") {
		t.Errorf("la web dice que la línea devuelta nació en la reversión @%d", back.Tx)
	}
	// «Ver antes» de quien la escribió pasa por la reversión y llega.
	before2 := "/equipo/demo/archivo/@" + strconv.FormatUint(added-1, 10) + "/c.go"
	if w := e.get(t, lines+"&antes="+strconv.FormatUint(added, 10)); w.Code != http.StatusSeeOther || !strings.HasPrefix(w.Header().Get("Location"), before2) {
		t.Errorf("antes de @%d: %d %q, se esperaba %s", added, w.Code, w.Header().Get("Location"), before2)
	}

	var why struct {
		Sources []struct{ Relation, Ref string }
	}
	read("why?path=c.go&lines=2", &why)
	var fromAPI, fromWeb []string
	for _, s := range why.Sources {
		if s.Relation == "wrote_lines" && strings.HasPrefix(s.Ref, "@") {
			fromAPI = append(fromAPI, s.Ref)
		}
	}
	panel := body(e.clickGet(t, "/equipo/demo/porque/c.go?lineas=2"))
	if group := regexp.MustCompile(`(?s)<h3>Escribió estas líneas</h3>(.*?)</section>`).FindStringSubmatch(panel); group != nil {
		for _, m := range regexp.MustCompile(`class="mono"[^>]*>(@\d+)<`).FindAllStringSubmatch(group[1], -1) {
			fromWeb = append(fromWeb, m[1])
		}
	}
	if want := []string{"@" + strconv.FormatUint(added, 10)}; !slices.Equal(fromAPI, want) || !slices.Equal(fromWeb, want) {
		t.Errorf("«por qué»: la web da %v y la API %v, se esperaba %v", fromWeb, fromAPI, want)
	}
}
