package web_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/store"
)

const (
	formsBase = "/equipo/jig/issues"
	formsDir  = ".jighub/ISSUE_TEMPLATE/"
)

// Plantillas con formulario de fábrica: se pintan los campos, se valida en el servidor sin perder lo escrito y el cuerpo
// del issue se compone con una sección por campo.
func TestIssuesFormsFactory(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	e.get(t, "/equipo/jig/tronco")

	b := body(e.get(t, formsBase+"/nuevo"))
	for _, want := range []string{"Algo no funciona", "Una idea", "Una pregunta", "Issue en blanco"} {
		if !strings.Contains(b, want) {
			t.Fatalf("el selector ofrece %q: %s", want, b[:min(len(b), 400)])
		}
	}
	b = body(e.get(t, formsBase+"/nuevo?plantilla=fallo"))
	for _, want := range []string{`name="campo_que-paso"`, `name="campo_esperaba"`, `name="campo_gravedad"`, `name="campo_comprobado"`,
		"Me bloquea", "Busqué un issue igual y no lo encontré", "Qué pasó", "(opcional)"} {
		if !strings.Contains(b, want) {
			t.Fatalf("el formulario de fallo lleva %q", want)
		}
	}
	if !strings.Contains(b, `id="campo-que-paso"`) || !strings.Contains(b, "required") || strings.Contains(b, `name="body"`) || !strings.Contains(b, formsBase+"/-/vista-previa") {
		t.Fatal("un formulario no tiene el cuadro de descripción, ofrece vista previa y marca lo requerido")
	}

	// Faltan los dos campos requeridos: 422, errores junto al campo y todo lo demás se conserva.
	w := e.post(t, formsBase, url.Values{"plantilla": {"fallo"}, "titulo": {"Se rompe al aprobar"}, "campo_version": {"@81"},
		"campo_reproducir": {"1. abro\n2. pulso"}, "campo_gravedad": {"Hay un rodeo"}, "campo_comprobado": {"Busqué un issue igual y no lo encontré"}}, nil)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("faltan requeridos: %d", w.Code)
	}
	b = body(w)
	if strings.Count(b, "Este campo es obligatorio.") < 4 || !strings.Contains(b, `href="#campo-que-paso"`) || !strings.Contains(b, `aria-invalid="true"`) {
		t.Fatalf("errores junto al campo y en el resumen: %s", b[:min(len(b), 600)])
	}
	for _, kept := range []string{`value="Se rompe al aprobar"`, `value="@81"`, "1. abro\n2. pulso", `value="Hay un rodeo" selected`, `value="Busqué un issue igual y no lo encontré" checked`} {
		if !strings.Contains(b, kept) {
			i := strings.Index(b, "campo_comprobado")
			t.Fatalf("se conserva %q: %s", kept, b[max(0, i-100):min(len(b), i+300)])
		}
	}
	if !strings.Contains(body(e.get(t, formsBase)), "Todavía no hay issues") {
		t.Fatal("un envío con errores no abre el issue")
	}

	// Sin título tampoco pasa, y el valor de un dropdown ajeno al formulario se rechaza.
	w = e.post(t, formsBase, url.Values{"plantilla": {"fallo"}, "titulo": {"  "}, "campo_que-paso": {"a"}, "campo_esperaba": {"b"}, "campo_gravedad": {"Crítica"}}, nil)
	if b = body(w); w.Code != http.StatusUnprocessableEntity || !strings.Contains(b, "Escribe un título.") || !strings.Contains(b, "Elige una de las opciones") {
		t.Fatalf("título vacío y opción ajena: %d", w.Code)
	}

	// Envío completo: el cuerpo es una sección por campo; lo vacío no requerido dice «Sin respuesta».
	w = e.post(t, formsBase, url.Values{"plantilla": {"fallo"}, "titulo": {"Se rompe al aprobar"}, "campo_que-paso": {"Sale <b>un error</b> 500"},
		"campo_esperaba": {"Que apruebe"}, "campo_gravedad": {"Me bloquea"}, "campo_comprobado": {"Busqué un issue igual y no lo encontré"}}, nil)
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != formsBase+"/1" {
		t.Fatalf("crear con formulario: %d %s %s", w.Code, w.Header().Get("Location"), body(w)[:min(len(body(w)), 300)])
	}
	b = body(e.get(t, formsBase+"/1"))
	for _, want := range []string{"Qué pasó", "Qué esperabas que pasara", "Cómo reproducirlo", "Versión", "Cuánto molesta", "Me bloquea", "Sin respuesta", "Busqué un issue igual y no lo encontré"} {
		if !strings.Contains(b, want) {
			t.Fatalf("la descripción compuesta lleva %q: %s", want, b[:min(len(b), 500)])
		}
	}
	if strings.Contains(b, "<b>un error</b>") {
		t.Fatal("lo escrito en un campo se escapa como cualquier markdown")
	}

	// La plantilla en blanco sigue ahí mientras el proyecto no la apague.
	w = e.post(t, formsBase, url.Values{"plantilla": {"-"}, "titulo": {"Suelto"}, "body": {"a mano"}}, nil)
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != formsBase+"/2" {
		t.Fatalf("issue en blanco: %d", w.Code)
	}
}

const formCustom = `
name: Fallo del servidor
about: Algo falla en producción
title: "[servidor] "
kind: issue
labels: [bug]
assignees: [fantasma]
body:
  - type: markdown
    value: |
      Si es una **urgencia**, avisa también en el chat.
  - type: input
    id: version
    label: Versión
    required: true
  - type: dropdown
    id: partes
    label: Partes afectadas
    multiple: true
    required: true
    options: [web, api, cli]
  - type: checkboxes
    id: pruebas
    label: Qué probaste
    options: [Reiniciar, Revisar el registro]
`

// Plantillas del proyecto: formulario propio, plantilla rota (se ignora y avisa), config.yml con enlaces y sin issues en blanco.
func TestIssuesFormsProject(t *testing.T) {
	e := newEnv(t)
	setFakeTemplates(t, map[string]string{
		"servidor.yml": formCustom,
		"vieja.md":     "---\nname: Vieja de markdown\nabout: Plantilla antigua\n---\n## Pasos\n",
		"rota.yml":     "name: Rota\nbody:\n  - type: radio\n    id: x\n    label: X\n    requierd: true\n",
		"config.yml": "blank_issues_enabled: false\ncontact_links:\n" +
			"  - name: Chat del equipo\n    url: https://chat.example.com/equipo\n    about: Para dudas rápidas\n" +
			"  - name: Malo\n    url: javascript:alert(1)\n",
	})
	e.login(t)
	e.get(t, "/equipo/jig/tronco")

	b := body(e.get(t, formsBase+"/nuevo"))
	for _, want := range []string{"Fallo del servidor", "Vieja de markdown", "Chat del equipo", "https://chat.example.com/equipo", "Para dudas rápidas",
		"rota.yml", "«requierd» no es un campo que conozca", "se ignora"} {
		if !strings.Contains(b, want) {
			t.Fatalf("el selector lleva %q: %s", want, b[:min(len(b), 800)])
		}
	}
	if strings.Contains(b, "Issue en blanco") || strings.Contains(b, "Algo no funciona") || strings.Contains(b, "javascript:") || strings.Contains(b, "Rota</b>") {
		t.Fatal("sin issues en blanco, sin las de fábrica (hay plantillas válidas), sin enlaces peligrosos ni plantillas rotas")
	}
	if !strings.Contains(b, "config.yml") || !strings.Contains(b, "dirección http o https") {
		t.Fatal("el aviso de config.yml dice qué enlace está mal")
	}
	if strings.Contains(body(e.get(t, formsBase+"/nuevo?plantilla=-")), `name="titulo"`) {
		t.Fatal("la plantilla en blanco no se abre si el proyecto la apagó")
	}

	// El formulario: prefijo del título, texto informativo en markdown, dropdown múltiple y casillas.
	b = body(e.get(t, formsBase+"/nuevo?plantilla=servidor"))
	for _, want := range []string{`value="[servidor] "`, "<strong>urgencia</strong>", `name="campo_partes"`, "multiple", `name="campo_pruebas"`, "Revisar el registro"} {
		if !strings.Contains(b, want) {
			t.Fatalf("formulario propio lleva %q", want)
		}
	}

	// Sin plantilla (o con una que no existe) no se acepta el envío.
	for _, slug := range []string{"", "-", "no-existe"} {
		w := e.post(t, formsBase, url.Values{"plantilla": {slug}, "titulo": {"Suelto"}, "body": {"a mano"}}, nil)
		if w.Code != http.StatusSeeOther || w.Header().Get("Location") != formsBase+"/nuevo" {
			t.Fatalf("sin plantilla (%q): %d %s", slug, w.Code, w.Header().Get("Location"))
		}
	}
	if !strings.Contains(body(e.get(t, formsBase)), "Todavía no hay issues") {
		t.Fatal("los rechazados no abrieron nada")
	}

	// Un dropdown múltiple y casillas: se conserva lo elegido al fallar y se compone al pasar.
	w := e.post(t, formsBase, url.Values{"plantilla": {"servidor"}, "titulo": {"[servidor] cae"}, "campo_partes": {"web", "cli"}, "campo_pruebas": {"Reiniciar"}}, nil)
	if b = body(w); w.Code != http.StatusUnprocessableEntity || !strings.Contains(b, "Este campo es obligatorio.") ||
		!strings.Contains(b, `value="web" selected`) || !strings.Contains(b, `value="cli" selected`) || !strings.Contains(b, `value="Reiniciar" checked`) {
		t.Fatalf("falta la versión: %d", w.Code)
	}
	w = e.post(t, formsBase, url.Values{"plantilla": {"servidor"}, "titulo": {"[servidor] cae"}, "campo_version": {"@85"}, "campo_partes": {"web", "cli"}, "campo_pruebas": {"Reiniciar"}}, nil)
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != formsBase+"/1" {
		t.Fatalf("crear: %d %s", w.Code, body(w)[:min(len(body(w)), 300)])
	}
	b = body(e.get(t, formsBase+"/1"))
	for _, want := range []string{"Partes afectadas", "web, cli", "Reiniciar", "Revisar el registro", "@85"} {
		if !strings.Contains(b, want) {
			t.Fatalf("el issue lleva %q: %s", want, b[:min(len(b), 600)])
		}
	}
	// El asignado «fantasma» no existe: se ignora y el issue se abre igual.
	if strings.Contains(b, "@fantasma") || strings.Contains(b, ">fantasma<") {
		t.Fatal("un asignado de plantilla que no existe se ignora")
	}

	// Quien no mantiene el proyecto no ve los avisos de plantillas rotas.
	ctx := t.Context()
	beto, _ := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "beto", DisplayName: "Beto"})
	rep := &env{srv: e.srv, h: e.h, q: e.q, service: e.service, pl: e.pl}
	rep.sessionFor(t, beto.ID)
	if w := rep.get(t, formsBase+"/nuevo"); w.Code == http.StatusOK && strings.Contains(body(w), "rota.yml") {
		t.Fatal("los avisos de plantilla son de quien mantiene el proyecto")
	}
}

// Valor inicial, casilla obligatoria y vista previa: la página los pinta, el servidor comprueba y la vista previa no abre nada.
func TestIssuesFormsValueRequiredOptionPreview(t *testing.T) {
	e := newEnv(t)
	setFakeTemplates(t, map[string]string{"alta.yml": "name: Alta\nbody:\n" +
		"  - type: input\n    id: version\n    label: Versión\n    value: \"@81\"\n" +
		"  - type: checkboxes\n    id: antes\n    label: Antes\n    options:\n      - Probé\n      - label: Busqué\n        required: true\n"})
	e.login(t)
	e.get(t, "/equipo/jig/tronco")

	b := body(e.get(t, formsBase+"/nuevo?plantilla=alta"))
	if !strings.Contains(b, `value="@81"`) || !strings.Contains(b, "(obligatoria)") || !strings.Contains(b, `value="Busqué" required`) {
		t.Fatalf("valor inicial y casilla obligatoria: %s", b[:min(len(b), 600)])
	}

	// Lo que se borró no vuelve a rellenarse al repintar.
	w := e.post(t, formsBase, url.Values{"plantilla": {"alta"}, "titulo": {"x"}, "campo_version": {""}}, nil)
	if b = body(w); w.Code != http.StatusUnprocessableEntity || !strings.Contains(b, "Falta marcar «Busqué».") || strings.Contains(b, `value="@81"`) {
		t.Fatalf("sin la casilla: %d", w.Code)
	}

	w = e.post(t, formsBase+"/-/vista-previa", url.Values{"plantilla": {"alta"}, "campo_version": {"<script>x</script> @82"}}, nil)
	if b = body(w); w.Code != http.StatusOK || !strings.Contains(b, "Versión") || !strings.Contains(b, "Falta marcar") || strings.Contains(b, "<script>") {
		t.Fatalf("vista previa: %d %s", w.Code, b)
	}
	if !strings.Contains(body(e.get(t, formsBase)), "Todavía no hay issues") {
		t.Fatal("la vista previa y el envío incompleto no abren nada")
	}
}

// Una plantilla con varios responsables: quien clasifica los ve todos marcados y no pierde ninguno al repintar.
func TestIssueFormKeepsEveryTemplateAssignee(t *testing.T) {
	e := newEnv(t)
	setFakeTemplates(t, map[string]string{"dos.md": "---\nname: Dos\nabout: Con dos responsables\nassignees: [ana, beto]\n---\nTexto\n"})
	e.login(t)
	e.get(t, "/equipo/jig/tronco")
	ctx := t.Context()
	beto, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "beto", DisplayName: "Beto"})
	if err != nil {
		t.Fatal(err)
	}
	org, err := e.q.GetOrgBySlug(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: beto.ID, Role: "reader"}); err != nil {
		t.Fatal(err)
	}

	both := []string{`value="ana" selected`, `value="beto" selected`}
	b := body(e.get(t, formsBase+"/nuevo?plantilla=dos"))
	for _, want := range both {
		if !strings.Contains(b, want) {
			t.Fatalf("el formulario marca a los dos: falta %q", want)
		}
	}
	w := e.post(t, formsBase, url.Values{"plantilla": {"dos"}, "titulo": {"  "}, "body": {"x"}, "asignado": {"ana", "beto"}}, nil)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("sin título: %d", w.Code)
	}
	b = body(w)
	for _, want := range both {
		if !strings.Contains(b, want) {
			t.Fatalf("al repintar siguen los dos: falta %q", want)
		}
	}
}
