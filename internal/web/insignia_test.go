package web_test

import (
	"bufio"
	"context"
	"encoding/json"
	"encoding/xml"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"jighub/internal/auth"
	"jighub/internal/config"
	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/web"
	"jighub/internal/web/vistas/vbase"
)

// ---------- generador ----------

var hexFill = regexp.MustCompile(`fill="(#[0-9a-f]{6})"`)

func luminance(hex string) float64 {
	v, _ := strconv.ParseUint(hex[1:], 16, 32)
	ch := func(c uint64) float64 {
		x := float64(c) / 255
		if x <= 0.03928 {
			return x / 12.92
		}
		return math.Pow((x+0.055)/1.055, 2.4)
	}
	return 0.2126*ch(v>>16&255) + 0.7152*ch(v>>8&255) + 0.0722*ch(v&255)
}

func contrast(a, b string) float64 {
	la, lb := luminance(a), luminance(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

func TestBadgeForPicksTheStateTheStatusStripShows(t *testing.T) {
	cases := []struct {
		name string
		st   vbase.Status
		want string
	}{
		{"verde al día", vbase.Status{Tip: 9, Green: 9, VerifyOn: true}, "verde @9"},
		{"con pendientes no es verde", vbase.Status{Tip: 9, Green: 7, Unverified: 2, VerifyOn: true}, "sin probar (2)"},
		{"sin @verde todavía", vbase.Status{Tip: 4, VerifyOn: true}, "sin probar (4)"},
		{"incidente manda sobre lo demás", vbase.Status{Tip: 9, Green: 9, Incident: true, VerifyOn: true}, "incidente"},
		{"sin verificador", vbase.Status{Tip: 9, Green: 0}, "sin verificador"},
	}
	for _, c := range cases {
		if got := web.BadgeFor(c.st).Value; got != c.want {
			t.Errorf("%s: %q, quería %q", c.name, got, c.want)
		}
	}
}

func TestRenderBadgeIsInertAccessibleAndReadableOnLightAndDark(t *testing.T) {
	sts := []vbase.Status{
		{Tip: 142, Green: 142, VerifyOn: true},
		{Tip: 142, Green: 100, Unverified: 42, VerifyOn: true},
		{Tip: 142, Green: 142, Incident: true, VerifyOn: true},
		{Tip: 142},
	}
	for _, st := range sts {
		b := web.BadgeFor(st)
		for _, estilo := range []string{"plano", "plano-cuadrado"} {
			svg := string(web.RenderBadge(b, estilo))
			// XML bien formado y sin nada ejecutable ni estilos.
			dec := xml.NewDecoder(strings.NewReader(svg))
			for {
				if _, err := dec.Token(); err != nil {
					if err.Error() != "EOF" {
						t.Fatalf("%s: XML mal formado: %v", b.Value, err)
					}
					break
				}
			}
			for _, bad := range []string{"<script", "style=", "<style", " on", "href=", "<image", "<foreignObject"} {
				if strings.Contains(svg, bad) {
					t.Errorf("%s: la insignia no debe contener %q", b.Value, bad)
				}
			}
			if !strings.Contains(svg, `role="img"`) || !strings.Contains(svg, `aria-label="`+b.Label+`: `+b.Value+`"`) || !strings.Contains(svg, "<title>"+b.Label+": "+b.Value+"</title>") {
				t.Errorf("%s: falta el texto accesible", b.Value)
			}
			wantRx := `rx="3"`
			if estilo == "plano-cuadrado" {
				wantRx = `rx="0"`
			}
			if !strings.Contains(svg, wantRx) {
				t.Errorf("%s/%s: falta %s", b.Value, estilo, wantRx)
			}
			// Fondos: etiqueta y valor; texto: blanco.
			fills := hexFill.FindAllStringSubmatch(svg, -1)
			var rects []string
			for _, m := range fills {
				rects = append(rects, m[1])
			}
			if len(rects) < 3 {
				t.Fatalf("%s: faltan colores: %v", b.Value, rects)
			}
			label, value, text := rects[0], rects[1], rects[len(rects)-1]
			for _, bg := range []string{label, value} {
				if c := contrast(text, bg); c < 4.5 {
					t.Errorf("%s: el texto %s sobre %s da %.2f:1 (AA pide 4,5:1)", b.Value, text, bg, c)
				}
			}
			// El valor es lo que lleva el estado: se separa del fondo claro y del oscuro de un README.
			for _, page := range []string{"#ffffff", "#0d1117"} {
				if c := contrast(value, page); c < 3 {
					t.Errorf("%s: el valor %s contra %s da %.2f:1 (los gráficos piden 3:1)", b.Value, value, page, c)
				}
			}
		}
	}
}

func TestRenderBadgeMeasuresTextWithoutLibraries(t *testing.T) {
	width := func(v string) int {
		svg := string(web.RenderBadge(web.Badge{Kind: "verde", Label: "tronco", Value: v}, "plano"))
		m := regexp.MustCompile(`<svg [^>]*width="(\d+)"`).FindStringSubmatch(svg)
		n, _ := strconv.Atoi(m[1])
		return n
	}
	if !(width("sin probar (1)") < width("sin probar (1234)")) {
		t.Error("más caracteres deben dar una insignia más ancha")
	}
	if !(width("iiii") < width("WWWW")) {
		t.Error("la tabla debe distinguir una i de una W")
	}
	// Un texto con acentos no rompe la medida ni el XML.
	svg := string(web.RenderBadge(web.Badge{Kind: "verde", Label: "tronco", Value: "revisión <&>"}, "plano"))
	if !strings.Contains(svg, "revisión &lt;&amp;&gt;") {
		t.Errorf("el texto debe ir escapado: %s", svg)
	}
}

// ---------- ruta ----------

// fakeTrunks es un jigd de juguete con un proyecto por estado de la insignia.
func fakeTrunks(t *testing.T) *jigd.Client {
	t.Helper()
	dir, _ := os.MkdirTemp("", "jh")
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "s")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	trunks := map[string]map[string]any{
		"pv": {"tip": 5, "green": 5, "green_full": 5, "green_scope": "full", "incident": nil, "unverified": 0, "verifying": false},
		"pp": {"tip": 5, "green": 3, "green_full": 3, "green_scope": "full", "incident": nil, "unverified": 2, "verifying": false},
		"pi": {"tip": 5, "green": 3, "green_full": 3, "green_scope": "full", "incident": map[string]any{"id": 1}, "unverified": 2, "verifying": false},
		"pn": {"tip": 5, "green": nil, "green_full": nil, "green_scope": nil, "incident": nil, "unverified": 5, "verifying": false},
		"pa": {"tip": 5, "green": 5, "green_full": 5, "green_scope": "full", "incident": nil, "unverified": 0, "verifying": false}, // privado
	}
	handler := func(op string, args map[string]any) (any, *jigd.Error) {
		proj, _ := args["project"].(string)
		switch op {
		case "ping":
			return map[string]any{"ok": true}, nil
		case "projects":
			return map[string]any{"projects": []string{"pv", "pp", "pi", "pn", "pa"}}, nil
		case "folders":
			return map[string]any{"project": proj, "tip": 5, "folders": []any{}, "trunk": trunks[proj]}, nil
		case "verify_status":
			return map[string]any{"enabled": proj != "pn", "mode": "idle", "tip": 5, "reverts": []any{}}, nil
		case "approval_policy":
			return map[string]any{"project": proj, "enabled": true, "zones": []any{map[string]any{"name": "pagos", "paths": []string{"pagos/**", "cobro.go"}}, map[string]any{"name": "infra", "paths": []string{"deploy/**"}}}, "sensitive_commands": []string{}, "source": map[string]any{"file": "jig.toml", "tx": 5}}, nil
		case "zone_for":
			if path, _ := args["path"].(string); strings.HasPrefix(path, "pagos/") {
				return map[string]any{"project": proj, "path": path, "zones": []any{map[string]any{"zone": "pagos", "rule": []string{"pagos/**"}}}, "held": true}, nil
			}
			return map[string]any{"project": proj, "path": args["path"], "zones": []any{}, "held": false}, nil
		case "cat":
			if path, _ := args["path"].(string); path == "pagos/cobro.go" || path == "src/a.go" {
				text := "package pagos\n"
				return map[string]any{"tx": 5, "path": path, "kind": "file", "size": len(text), "hash": "h", "mode": "0644", "content": text, "encoding": "utf8", "offset": 0, "length": len(text), "eof": true}, nil
			}
			return nil, &jigd.Error{Code: "NotFound", Message: "no existe"}
		case "show":
			return map[string]any{"tx": args["tx"], "agent": "bea", "kind": map[string]any{"type": "land"}, "motive": "cambia el cobro", "task": "t", "links": map[string]any{"in": []any{}, "out": []any{}},
				"agent_says": map[string]any{}, "changes": []any{map[string]any{"op": "modify", "path": "pagos/cobro.go", "size": 20}},
				"server_saw": map[string]any{
					"zones":       []any{map[string]any{"command": "pagos", "duration_ms": 1200}},
					"approved_by": "ana",
					"approval": map[string]any{"id": "A3", "state": "landed", "tx": args["tx"], "created_unix_ms": 1797865600000,
						"reasons":  []any{map[string]any{"kind": "zone", "trigger": "path", "zone": "pagos", "rule": []string{"pagos/**"}, "matched_paths": []string{"pagos/cobro.go"}, "omitted": 2}},
						"decision": map[string]any{"by": "ana", "human": "ana", "time": 1797865650000, "reason": "nota interna"}},
				}}, nil
		}
		return nil, &jigd.Error{Code: "InvalidArgument", Message: "operación desconocida: " + op}
	}
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				line, _ := bufio.NewReader(conn).ReadBytes('\n')
				var req struct {
					ID   string
					Op   string
					Args map[string]any
				}
				_ = json.Unmarshal(line, &req)
				res, e := handler(req.Op, req.Args)
				resp := map[string]any{"id": req.ID}
				if e != nil {
					resp["ok"], resp["error"] = false, map[string]any{"code": e.Code, "message": e.Message}
				} else {
					resp["ok"], resp["result"] = true, res
				}
				b, _ := json.Marshal(resp)
				conn.Write(append(b, '\n'))
			}()
		}
	}()
	return jigd.New(sock)
}

func newTrunksEnv(t *testing.T) *env {
	t.Helper()
	pool := dbtest.Pool(t)
	cfg := config.Config{Mode: config.ModeSingle, BaseURL: "http://localhost:8080", OrgSlug: "equipo", OrgName: "Equipo", OrgPublic: true, SyncAll: true, DataDir: t.TempDir()}
	srv, err := web.New(context.Background(), cfg, pool, fakeTrunks(t))
	if err != nil {
		t.Fatal(err)
	}
	srv.Bootstrap(context.Background())
	q := store.New(pool)
	svc, _ := auth.New(pool, q, cfg.BaseURL, false)
	e := &env{srv: srv, h: srv.Handler(), service: svc, q: q, pl: pool}
	ctx := context.Background()
	org, _ := q.GetOrgBySlug(ctx, "equipo")
	for _, slug := range []string{"pv", "pp", "pi", "pn"} {
		p, err := q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: slug})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := q.SetProjectVisibility(ctx, store.SetProjectVisibilityParams{ID: p.ID, Visibility: "public"}); err != nil {
			t.Fatal(err)
		}
	}
	return e
}

func TestBadgeRouteServesEachStateToAnonymousReaders(t *testing.T) {
	e := newTrunksEnv(t)
	for slug, want := range map[string]string{
		"pv": "verde @5",
		"pp": "sin probar (2)",
		"pi": "incidente",
		"pn": "sin verificador",
	} {
		w := e.get(t, "/equipo/"+slug+"/insignia/verde.svg")
		if w.Code != http.StatusOK {
			t.Fatalf("%s: %d", slug, w.Code)
		}
		h := w.Header()
		if h.Get("Content-Type") != "image/svg+xml; charset=utf-8" {
			t.Errorf("%s: Content-Type %q", slug, h.Get("Content-Type"))
		}
		if h.Get("Cache-Control") != "public, no-cache" {
			t.Errorf("%s: Cache-Control %q", slug, h.Get("Cache-Control"))
		}
		if csp := h.Get("Content-Security-Policy"); !strings.Contains(csp, "default-src 'none'") || strings.Contains(csp, "script-src") {
			t.Errorf("%s: la CSP de la insignia debe cerrar todo: %q", slug, csp)
		}
		if h.Get("ETag") == "" {
			t.Errorf("%s: falta ETag", slug)
		}
		if got := h.Get("Cross-Origin-Resource-Policy"); got != "cross-origin" {
			t.Errorf("%s: la insignia se incrusta en otros sitios y necesita CORP cross-origin: %q", slug, got)
		}
		if b := body(w); !strings.Contains(b, "<title>tronco: "+want+"</title>") {
			t.Errorf("%s: esperaba %q en %s", slug, want, b)
		}
	}
}

func TestBadgeRouteETagAnd304AndStyles(t *testing.T) {
	e := newTrunksEnv(t)
	w := e.get(t, "/equipo/pv/insignia/verde.svg")
	etag := w.Header().Get("ETag")
	r := httptest.NewRequest(http.MethodGet, "http://localhost:8080/equipo/pv/insignia/verde.svg", nil)
	r.Header.Set("If-None-Match", etag)
	w2 := httptest.NewRecorder()
	e.h.ServeHTTP(w2, r)
	if w2.Code != http.StatusNotModified || w2.Body.Len() != 0 {
		t.Fatalf("con la misma ETag debe dar 304 vacío: %d (%d bytes)", w2.Code, w2.Body.Len())
	}
	sq := e.get(t, "/equipo/pv/insignia/verde.svg?estilo=plano-cuadrado")
	if sq.Code != 200 || !strings.Contains(body(sq), `rx="0"`) || sq.Header().Get("ETag") == etag {
		t.Errorf("plano-cuadrado: %d, ETag igual a la del plano", sq.Code)
	}
	if w := e.get(t, "/equipo/pv/insignia/verde.svg?estilo=plano&tronco=principal"); w.Code != 200 {
		t.Errorf("el parámetro reservado «tronco» no debe romper nada: %d", w.Code)
	}
	if w := e.get(t, "/equipo/pv/insignia/verde.svg?estilo=3d"); w.Code != http.StatusBadRequest {
		t.Errorf("un estilo desconocido debe dar 400: %d", w.Code)
	}
}

func TestBadgeRouteHidesPrivateProjectsEvenFromMembers(t *testing.T) {
	e := newTrunksEnv(t)
	missing := e.get(t, "/equipo/no-existe/insignia/verde.svg")
	private := e.get(t, "/equipo/pa/insignia/verde.svg")
	if private.Code != http.StatusNotFound || missing.Code != http.StatusNotFound {
		t.Fatalf("privado %d, inexistente %d: ambos deben dar 404", private.Code, missing.Code)
	}
	if body(private) != body(missing) || private.Header().Get("Content-Type") != missing.Header().Get("Content-Type") {
		t.Error("el 404 de un privado no debe distinguirse del de uno que no existe")
	}
	// Ni con sesión de dueño: la insignia es una imagen pública, no depende de quién la pide.
	e.login(t)
	if w := e.get(t, "/equipo/pa/insignia/verde.svg"); w.Code != http.StatusNotFound {
		t.Errorf("un privado no sirve insignia ni a su dueño: %d", w.Code)
	}
	// Los ajustes sí dicen por qué no se ve.
	if b := body(e.get(t, "/equipo/pa/ajustes")); !strings.Contains(b, "Insignia para tu README") || !strings.Contains(b, "La insignia solo la sirve un proyecto público") {
		t.Error("los ajustes de un privado deben explicar que la insignia pide un proyecto público")
	}
}

func TestSettingsShowBadgeMarkdownReadyToCopy(t *testing.T) {
	e := newTrunksEnv(t)
	e.login(t)
	b := body(e.get(t, "/equipo/pv/ajustes"))
	for _, want := range []string{
		"Insignia para tu README",
		`[![Estado del tronco de pv](http://localhost:8080/equipo/pv/insignia/verde.svg)](http://localhost:8080/equipo/pv/tronco)`,
		`src="/equipo/pv/insignia/verde.svg"`,
		`data-copiado="Markdown copiado"`,
		">Copiar<",
	} {
		if !strings.Contains(b, want) {
			t.Errorf("ajustes: falta %q", want)
		}
	}
	if strings.Contains(b, " style=") {
		t.Error("los ajustes no deben llevar estilos en línea")
	}
}

func TestChangePageListsZonesWithPatternsAndApprover(t *testing.T) {
	e := newTrunksEnv(t)
	// Sin sesión: las zonas (están en el jig.toml público) y que se aprobó; ni quién, ni el número de la aprobación, ni sus notas.
	b := sinRecursos(body(e.get(t, "/equipo/pv/cambio/4")))
	for _, want := range []string{"Zonas protegidas", "pagos", "pagos/**", "Su comprobación propia pasó en 1,2 s", "Esperó a una persona antes de entrar."} {
		if !strings.Contains(b, want) {
			t.Errorf("anónimo: falta %q", want)
		}
	}
	for _, leak := range []string{"Lo aprobó", "A3", "Ver la aprobación", "nota interna", "duration_ms", `[{"command"`} {
		if strings.Contains(b, leak) {
			t.Errorf("anónimo: no debe ver %q", leak)
		}
	}
	e.login(t)
	b = body(e.get(t, "/equipo/pv/cambio/4"))
	for _, want := range []string{"Zonas protegidas", "pagos/**", "pagos/cobro.go", "y 2 más", "Lo aprobó", "<b>ana</b>", `href="/equipo/pv/aprobaciones#A3"`, "Ver la aprobación"} {
		if !strings.Contains(b, want) {
			t.Errorf("miembro: falta %q", want)
		}
	}
	if strings.Contains(b, "duration_ms") || strings.Contains(b, `[{"command"`) {
		t.Error("las zonas no deben salir como JSON crudo")
	}
}

func TestFileViewNotesProtectedZoneOnlyWhenHeld(t *testing.T) {
	e := newTrunksEnv(t)
	b := body(e.get(t, "/equipo/pv/archivo/pagos/cobro.go"))
	if !strings.Contains(b, `<span class="zona-ins-t">zona protegida</span>`) || !strings.Contains(b, `<b class="zona-ins-n">pagos</b>`) || !strings.Contains(b, "espera a una persona") {
		t.Errorf("falta la insignia de zona en una ruta protegida")
	}
	if b := body(e.get(t, "/equipo/pv/archivo/src/a.go")); strings.Contains(b, "zona protegida") {
		t.Error("una ruta fuera de las zonas no lleva insignia")
	}
}

func TestBadgeAgentsOption(t *testing.T) {
	e := newTrunksEnv(t)
	ctx := context.Background()
	org, _ := e.q.GetOrgBySlug(ctx, "equipo")
	p, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "pv"})
	if err != nil {
		t.Fatal(err)
	}
	for i, agent := range []string{"robot", "Otro"} { // dos agentes distintos con un land en las últimas 24 h
		if _, err := e.pl.Exec(ctx, `INSERT INTO trunk_index (project_id, tx, parent, kind, agent, motive, task, folder, files, has_notes, landed_at)
			VALUES ($1, $2, $3, 'land', $4, 'm', 't', 'f', 1, false, now())`, p.ID, 9001+i, 9000+i, agent); err != nil {
			t.Fatal(err)
		}
	}
	e.srv.ClearCacheForTest()
	if b := body(e.get(t, "/equipo/pv/insignia/verde.svg")); strings.Contains(b, "agentes trabajando") {
		t.Errorf("sin ?agentes=1 la insignia no cuenta agentes: %s", b)
	}
	for _, estilo := range []string{"plano", "plano-cuadrado"} {
		b := body(e.get(t, "/equipo/pv/insignia/verde.svg?agentes=1&estilo="+estilo))
		if !strings.Contains(b, "<title>tronco: verde @5 · 2 agentes trabajando</title>") || !strings.Contains(b, `aria-label="tronco: verde @5 · 2 agentes trabajando"`) {
			t.Errorf("estilo %s: falta «· 2 agentes trabajando» en el valor y en el título accesible: %s", estilo, b)
		}
	}
	// Sin agentes con cambios recientes no se añade nada, aunque se pida.
	if b := body(e.get(t, "/equipo/pp/insignia/verde.svg?agentes=1")); strings.Contains(b, "trabajando") {
		t.Errorf("con 0 agentes no se escribe «0 agentes»: %s", b)
	}
}

// Con clave o publicada en un proyecto que no es público, la insignia dice el estado y nada más.
func TestInsigniaPublicadaSinRecuentoDeAgentes(t *testing.T) {
	e := newTrunksEnv(t)
	ctx := context.Background()
	org, _ := e.q.GetOrgBySlug(ctx, "equipo")
	p, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "pv"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.pl.Exec(ctx, `INSERT INTO trunk_index (project_id, tx, parent, kind, agent, motive, task, folder, files, has_notes, landed_at)
		VALUES ($1, 9001, 9000, 'land', 'robot', 'm', 't', 'f', 1, false, now())`, p.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.q.SetProjectVisibility(ctx, store.SetProjectVisibilityParams{ID: p.ID, Visibility: "private"}); err != nil {
		t.Fatal(err)
	}
	e.login(t)
	const settings = "/equipo/pv/ajustes/insignias"
	if w := e.cpost(t, settings, url.Values{"insignia": {"verde"}, "publicar": {"1"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("publicar: %d\n%s", w.Code, body(w))
	}
	key := regexp.MustCompile(`jhi_[A-Za-z0-9_-]{43}`).FindString(body(e.cpost(t, settings+"/clave", url.Values{})))
	if key == "" {
		t.Fatal("no enseña la clave")
	}
	e.srv.ClearCacheForTest()
	const badge = "/equipo/pv/insignia/verde.svg?agentes=1"
	anon := &env{h: e.h}
	for who, w := range map[string]*httptest.ResponseRecorder{"con clave": anon.get(t, badge+"&clave="+key), "con permiso": e.get(t, badge)} {
		if b := body(w); w.Code != http.StatusOK || !strings.Contains(b, "verde @5") || strings.Contains(b, "trabajando") {
			t.Errorf("%s: %d %s", who, w.Code, b)
		}
	}
}
