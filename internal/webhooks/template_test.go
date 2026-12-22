package webhooks_test

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"jighub/internal/webhooks"
)

func payload(t *testing.T, data map[string]any) []byte {
	t.Helper()
	raw, err := json.Marshal(webhooks.Envelope{ID: "e1", Type: webhooks.IssueOpened, CreatedAt: time.Unix(1_800_000_000, 0).UTC(), Org: "acme",
		Actor: "ana", Project: &webhooks.ProjectRef{Slug: "abierto", Name: "Abierto", URL: "https://h/acme/abierto"}, Data: data})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func render(t *testing.T, tpl string, data map[string]any) map[string]any {
	t.Helper()
	out, err := webhooks.RenderTemplate(tpl, payload(t, data))
	if err != nil {
		t.Fatalf("%s: %v", tpl, err)
	}
	var m map[string]any
	if err := json.Unmarshal(out, &m); err != nil {
		t.Fatalf("no es JSON: %v\n%s", err, out)
	}
	return m
}

func TestPlantillaSustituyeYEscapa(t *testing.T) {
	hostile := "\"},\"admin\":true,\"x\":\"\\ \n\r\t\x00\u2028 </script> {{data.motive}} 🎉"
	m := render(t, `{"titulo":"Nuevo: {{data.title}}", "suelto": {{data.title}}, "n": {{ data.number }}, "nt": "{{data.number}}",
		"falta": {{data.task}}, "ft": "{{data.task}}", "l": {{data.tests}}, "lt": "{{data.tests}}", "p": "{{project.slug}}",
		"r": "{{data.body|4}}", "rs": {{data.body|4}}, "s": "{{summary.severity}}", "h": {{data.hidden_text}}}`,
		map[string]any{"title": hostile, "number": 7, "motive": "NO", "tests": []string{"a\"b"}, "body": "ñandúes", "hidden_text": true})
	if _, ok := m["admin"]; ok || len(m) != 13 {
		t.Fatalf("un dato cambió la forma del cuerpo: %v", m)
	}
	// La sustitución es de una pasada: el {{data.motive}} que venía en el título sale tal cual.
	if m["titulo"] != "Nuevo: "+hostile || m["suelto"] != hostile {
		t.Fatalf("título: %q %q", m["titulo"], m["suelto"])
	}
	if m["n"] != float64(7) || m["nt"] != "7" || m["falta"] != nil || m["ft"] != "" || m["lt"] != `["a\"b"]` || m["p"] != "abierto" || m["h"] != true {
		t.Fatalf("valores: %v", m)
	}
	if m["r"] != "ñan…" || m["rs"] != "ñan…" || m["s"] != "info" {
		t.Fatalf("recorte: %q %q %v", m["r"], m["rs"], m["s"])
	}
	// Una barra escrita antes del marcador no anula el escapado.
	if m := render(t, `{"a":"\\{{data.title}}\""}`, map[string]any{"title": `"`}); m["a"] != `\""` {
		t.Fatalf("barra: %q", m["a"])
	}
	// Los números salen como llegaron.
	out, err := webhooks.RenderTemplate(`{"tx":{{data.tx}}}`, []byte(`{"data":{"tx":9007199254740993}}`))
	if err != nil || string(out) != `{"tx":9007199254740993}` {
		t.Fatalf("número: %s %v", out, err)
	}
}

func TestPlantillasQueNoValen(t *testing.T) {
	for _, bad := range []string{
		"", `{`, `hola {{data.title}}`,
		`{"a":{{nope}}}`, `{"a":{{data}}}`, `{"a":"{{data.secreto}}"}`, `{"a":"{{env.HOME}}"}`, `{"a":"{{.Data}}"}`,
		`{"a":"{{range .}}"}`, `{"a":"{{printf \"%s\" data.title}}"}`, `{"a":"{{data.title | upper}}"}`,
		`{"a":1{{data.tx}}}`, `{"a":-{{data.tx}}}`, `{ {{data.tx}}: 1}`, `{"a":{{data.tx}}{{data.tx}}}`, `{"a":tru{{data.tx}}}`,
		`{"a":"{{data.title}"}`, `{"a":"{{data.title"}`, `{"a":{{{data.tx}}}}`,
		`{"a":"\{{data.title}}"}`, `{"a":"\u00{{data.tx}}"}`, `{"a":"\`,
		`{"a":"{{data.title|0}}"}`, `{"a":"{{data.title|-1}}"}`, `{"a":"{{data.title|x}}"}`, `{"a":"{{data.title|2001}}"}`, `{"a":"{{data.title|1|2}}"}`,
		`{"a":"` + strings.Repeat("x", webhooks.MaxTemplateBytes) + `"}`,
		`{"a":"` + strings.Repeat("{{org}}", webhooks.MaxTemplateMarkers+1) + `"}`,
		`{"a":"{{` + strings.Repeat(" ", 200) + `org}}"}`,
		"{\"a\":\"\xff\"}", "{\"a\":\"\x00\"}",
	} {
		var te *webhooks.TemplateError
		if _, err := webhooks.ParseTemplate(bad); !errors.As(err, &te) {
			t.Errorf("%.60q debía rechazarse: %v", bad, err)
		}
	}
	// Muchas llaves abiertas sin cerrar no cuestan más que recorrerlas.
	if _, err := webhooks.ParseTemplate(strings.Repeat("{{", webhooks.MaxTemplateBytes/2)); err == nil {
		t.Fatal("llaves sin cerrar")
	}
	if _, err := webhooks.ParseTemplate(`{"a":"` + strings.Repeat("{{org}}", webhooks.MaxTemplateMarkers) + `"}`); err != nil {
		t.Fatalf("en el tope de marcadores: %v", err)
	}
}

func TestPlantillaConTopeDeCuerpo(t *testing.T) {
	big := map[string]any{"body": strings.Repeat("<", 30_000), "tests": []string{strings.Repeat("a", 30_000)}}
	for _, tpl := range []string{
		`{"a":"{{data.body}}"}`,
		`[{{data.tests}},{{data.tests}},{{data.tests}}]`,
		`{"a":"` + strings.Repeat("{{data.body|2000}}", 8) + `"}`,
	} {
		if _, err := webhooks.RenderTemplate(tpl, payload(t, big)); !errors.Is(err, webhooks.ErrTemplateBodySize) {
			t.Errorf("%.60s: %v", tpl, err)
		}
	}
	out, err := webhooks.RenderTemplate(`{"a":"{{data.body|100}}"}`, payload(t, big))
	if err != nil || len(out) > 700 || !utf8.Valid(out) {
		t.Fatalf("recortado cabe: %d %v", len(out), err)
	}
}

func TestPlantillaConoceTodosLosCamposYTodasLasMuestras(t *testing.T) {
	for _, ty := range webhooks.Types {
		d := strings.ReplaceAll(ty.Data, "subject {kind, key, title}", "subject.kind, subject.key, subject.title")
		for _, f := range strings.Split(d, ",") {
			if !slices.Contains(webhooks.TemplateFields, "data."+strings.TrimSpace(f)) {
				t.Errorf("%s: falta data.%s en TemplateFields", ty.Name, strings.TrimSpace(f))
			}
		}
	}
	s := webhooks.New(nil, webhooks.Config{BaseURL: "https://hub.example.com"})
	types := []string{webhooks.Ping}
	for _, ty := range webhooks.Types {
		types = append(types, ty.Name)
	}
	// Los campos ya no caben en una sola plantilla: se reparten en las que hagan falta.
	for fields := range slices.Chunk(webhooks.TemplateFields, webhooks.MaxTemplateMarkers) {
		var parts []string
		for i, f := range fields {
			parts = append(parts, `"k`+strings.Repeat("x", i)+`":{{`+f+`}}`)
		}
		all := "{" + strings.Join(parts, ",") + "}"
		for _, ty := range types {
			out, err := s.Preview(all, ty)
			if err != nil || !json.Valid(out) {
				t.Fatalf("%s: %v %s", ty, err, out)
			}
		}
	}
	if out, err := s.Preview(`{"org":{{org}}}`, webhooks.Ping); err != nil || !strings.Contains(string(out), "tu-org") {
		t.Fatalf("la muestra trae la organización: %v %s", err, out)
	}
	var ue *webhooks.UnknownEventError
	for _, bad := range []string{"*", "no.existe"} {
		if _, err := s.Preview(`{}`, bad); !errors.As(err, &ue) {
			t.Fatalf("%s: %v", bad, err)
		}
	}
}

func TestElCuerpoDeLaPlantillaVaFirmado(t *testing.T) {
	e := setup(t)
	r := newRecv(200)
	defer r.srv.Close()
	sc := webhooks.Scope{OrgID: e.org.ID, ProjectID: &e.p.ID}
	in := webhooks.Input{Name: "propio", URL: r.srv.URL, Events: []string{webhooks.LandCreated}, Template: "{\r\n \"texto\": \"{{data.motive}}\",\r\n \"cambio\": {{data.tx}}\r\n}"}
	h, sec, err := e.s.Create(e.ctx, sc, nil, in)
	if err != nil || h.Template != "{\n \"texto\": \"{{data.motive}}\",\n \"cambio\": {{data.tx}}\n}" {
		t.Fatalf("crear: %q %v", h.Template, err)
	}
	e.s.Emit(e.ctx, webhooks.Event{Org: e.org, Project: e.p, Type: webhooks.LandCreated, Data: map[string]any{"tx": 12, "motive": `arregla "esto"`}})
	if r.count() != 1 {
		t.Fatalf("entregas: %d", r.count())
	}
	hit := r.hits[0]
	if string(hit.body) != "{\n \"texto\": \"arregla \\\"esto\\\"\",\n \"cambio\": 12\n}" {
		t.Fatalf("cuerpo: %s", hit.body)
	}
	if err := webhooks.Verify(sec, hit.h.Get(webhooks.HeaderSignature), hit.body, time.Now(), time.Minute); err != nil {
		t.Fatalf("la firma va sobre el cuerpo final: %v", err)
	}
	if hit.h.Get(webhooks.HeaderEvent) != webhooks.LandCreated || !strings.HasPrefix(hit.h.Get("Content-Type"), "application/json") {
		t.Fatalf("cabeceras: %v", hit.h)
	}
	// El historial guarda el evento, no el cuerpo rellenado.
	list, _, err := e.s.Deliveries(e.ctx, h.ID, webhooks.Cursor{}, 10)
	if err != nil || len(list) != 1 || !strings.Contains(string(list[0].Payload), `"org"`) {
		t.Fatalf("historial: %+v %v", list, err)
	}

	// No vale con un formato de chat ni con una plantilla rota; quitarla vuelve al evento completo.
	for _, f := range []string{"slack", "discord", "teams"} {
		bad := in
		bad.Format = f
		if _, _, err := e.s.Create(e.ctx, sc, nil, bad); !errors.Is(err, webhooks.ErrTemplateFormat) {
			t.Fatalf("%s: %v", f, err)
		}
		if _, err := e.s.Update(e.ctx, h.ID, bad); !errors.Is(err, webhooks.ErrTemplateFormat) {
			t.Fatalf("%s al editar: %v", f, err)
		}
	}
	bad := in
	bad.Template = `{"a":{{nope}}}`
	var te *webhooks.TemplateError
	if _, err := e.s.Update(e.ctx, h.ID, bad); !errors.As(err, &te) {
		t.Fatalf("plantilla rota: %v", err)
	}
	in.Template = ""
	if h, err = e.s.Update(e.ctx, h.ID, in); err != nil || h.Template != "" {
		t.Fatalf("quitar: %q %v", h.Template, err)
	}
	e.s.Emit(e.ctx, webhooks.Event{Org: e.org, Project: e.p, Type: webhooks.LandCreated, Data: map[string]any{"tx": 13}})
	var ev webhooks.Envelope
	if r.count() != 2 || json.Unmarshal(r.hits[1].body, &ev) != nil || ev.Type != webhooks.LandCreated {
		t.Fatalf("sin plantilla va el evento: %d", r.count())
	}
}
