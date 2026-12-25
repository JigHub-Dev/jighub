package issues

import (
	"strings"
	"testing"
)

const formOK = `
name: Algo no funciona
about: Cuenta qué pasó
title: "[fallo] "
kind: Pregunta
labels: [bug, " bug ", apto]
assignees: [robot]
body:
  - type: markdown
    value: Antes de seguir, **busca** si ya existe.
  - type: input
    id: version
    label: Versión
    placeholder: "@81"
  - type: textarea
    id: pasos
    label: Pasos
    required: true
  - type: dropdown
    id: gravedad
    label: Gravedad
    options: [Alta, Media, Baja]
  - type: dropdown
    id: partes
    label: Partes
    multiple: true
    options: [web, api, cli]
  - type: checkboxes
    id: ok
    label: Antes de enviar
    required: true
    options: [Busqué un issue igual, Es reproducible]
`

func TestParseForm(t *testing.T) {
	tpl, probs := ParseForm("fallo", []byte(formOK))
	if len(probs) > 0 {
		t.Fatalf("problemas: %v", probs)
	}
	if !tpl.Form || tpl.Name != "Algo no funciona" || tpl.Title != "[fallo] " || tpl.Kind != "pregunta" {
		t.Fatalf("cabecera: %+v", tpl)
	}
	if len(tpl.Labels) != 2 || tpl.Labels[0] != "bug" || tpl.Labels[1] != "apto" || len(tpl.Assignees) != 1 {
		t.Fatalf("listas: %v %v", tpl.Labels, tpl.Assignees)
	}
	if len(tpl.Fields) != 6 || tpl.Fields[0].Type != FieldMarkdown || tpl.Fields[0].Answerable() || !strings.Contains(tpl.Fields[0].Text, "busca") {
		t.Fatalf("campos: %+v", tpl.Fields)
	}
	if f := tpl.Fields[4]; !f.Multiple || len(f.Options) != 3 {
		t.Fatalf("dropdown múltiple: %+v", f)
	}
	if !tpl.Fields[2].Required || tpl.Fields[1].Placeholder != "@81" {
		t.Fatalf("required/placeholder: %+v", tpl.Fields[1:3])
	}
}

func TestParseFormProblems(t *testing.T) {
	cases := []struct{ name, src, want string }{
		{"vacío", "", "vacío"},
		{"yaml roto", "name: [a\nbody: x", "línea"},
		{"tabulador", "name: a\nbody:\n\t- type: input", "tabulador"},
		{"clave desconocida", "name: a\nbody:\n  - type: input\n    id: a\n    label: A\n    requierd: true\n", "«requierd»"},
		{"required no es booleano", "name: a\nbody:\n  - type: input\n    id: a\n    label: A\n    required: quizá\n", "verdadero o falso"},
		{"sin nombre", "body:\n  - type: input\n    id: a\n    label: A\n", "falta `name`"},
		{"kind malo", "name: a\nkind: tarea\nbody:\n  - type: input\n    id: a\n    label: A\n", "issue, pregunta o idea"},
		{"sin body", "name: a\n", "falta `body`"},
		{"tipo inexistente", "name: a\nbody:\n  - type: radio\n    id: a\n    label: A\n", "«radio» no existe"},
		{"sin id", "name: a\nbody:\n  - type: input\n    label: A\n", "falta `id`"},
		{"id malo", "name: a\nbody:\n  - type: input\n    id: con espacio\n    label: A\n", "no vale"},
		{"id repetido", "name: a\nbody:\n  - type: input\n    id: x\n    label: A\n  - type: input\n    id: x\n    label: B\n", "repetido"},
		{"sin label", "name: a\nbody:\n  - type: input\n    id: x\n", "falta `label`"},
		{"dropdown sin opciones", "name: a\nbody:\n  - type: dropdown\n    id: x\n    label: A\n", "faltan `options`"},
		{"opciones repetidas", "name: a\nbody:\n  - type: checkboxes\n    id: x\n    label: A\n    options: [a, A]\n", "vacías o repetidas"},
		{"options en input", "name: a\nbody:\n  - type: input\n    id: x\n    label: A\n    options: [a]\n", "solo vale en dropdown"},
		{"multiple en input", "name: a\nbody:\n  - type: input\n    id: x\n    label: A\n    multiple: true\n", "solo vale en dropdown"},
		{"markdown sin texto", "name: a\nbody:\n  - type: markdown\n  - type: input\n    id: x\n    label: A\n", "falta `value`"},
		{"solo markdown", "name: a\nbody:\n  - type: markdown\n    value: hola\n", "al menos un campo"},
	}
	for _, c := range cases {
		_, probs := ParseForm("x", []byte(c.src))
		if len(probs) == 0 || !strings.Contains(strings.Join(probs, " | "), c.want) {
			t.Errorf("%s: esperaba «%s», salió %v", c.name, c.want, probs)
		}
	}
}

func TestCompose(t *testing.T) {
	tpl, _ := ParseForm("fallo", []byte(formOK))
	body, errs := tpl.Compose(Answers{
		"version":  {"  @81 \n por\tfin "},
		"pasos":    {"1. Abro\r\n2. Pulso\n\n### Un título dentro"},
		"gravedad": {"Media"},
		"partes":   {"web", "cli"},
		"ok":       {"Es reproducible"},
	})
	if len(errs) > 0 {
		t.Fatalf("errores: %v", errs)
	}
	want := "### Versión\n\n@81 por fin\n\n" +
		"### Pasos\n\n1. Abro\n2. Pulso\n\n### Un título dentro\n\n" +
		"### Gravedad\n\nMedia\n\n" +
		"### Partes\n\nweb, cli\n\n" +
		"### Antes de enviar\n\n- [ ] Busqué un issue igual\n- [x] Es reproducible\n"
	if body != want {
		t.Fatalf("cuerpo:\n%q\nesperado:\n%q", body, want)
	}

	// Vacío y no requerido: «Sin respuesta»; los requeridos fallan por id.
	body, errs = tpl.Compose(Answers{})
	if body != "" || errs["pasos"] == "" || errs["ok"] == "" || errs["version"] != "" || errs["gravedad"] != "" {
		t.Fatalf("faltan requeridos: %q %v", body, errs)
	}
	body, errs = tpl.Compose(Answers{"pasos": {"x"}, "ok": {"Busqué un issue igual"}})
	if len(errs) > 0 || !strings.Contains(body, "### Versión\n\n"+EmptyAnswer) || !strings.Contains(body, "### Gravedad\n\n"+EmptyAnswer) ||
		!strings.Contains(body, "- [x] Busqué un issue igual\n- [ ] Es reproducible") {
		t.Fatalf("vacíos: %v\n%s", errs, body)
	}

	// Valores que el formulario no ofrece.
	_, errs = tpl.Compose(Answers{"pasos": {"x"}, "ok": {"otra"}, "gravedad": {"Crítica"}, "partes": {"web", "nada"}})
	if errs["ok"] == "" || errs["gravedad"] == "" || errs["partes"] == "" {
		t.Fatalf("opciones ajenas: %v", errs)
	}
	_, errs = tpl.Compose(Answers{"pasos": {"x"}, "ok": {"Es reproducible"}, "gravedad": {"Alta", "Baja"}})
	if errs["gravedad"] == "" {
		t.Fatalf("un dropdown simple no admite dos: %v", errs)
	}
	// Topes.
	_, errs = tpl.Compose(Answers{"pasos": {strings.Repeat("a", 20001)}, "ok": {"Es reproducible"}, "version": {strings.Repeat("v", 501)}})
	if errs["pasos"] == "" || errs["version"] == "" {
		t.Fatalf("topes: %v", errs)
	}
}

func TestComposeTooLong(t *testing.T) {
	var src strings.Builder
	src.WriteString("name: a\nbody:\n")
	for _, id := range []string{"a", "b", "c"} {
		src.WriteString("  - type: textarea\n    id: " + id + "\n    label: " + strings.ToUpper(id) + "\n")
	}
	tpl, probs := ParseForm("x", []byte(src.String()))
	if len(probs) > 0 {
		t.Fatal(probs)
	}
	big := strings.Repeat("palabra ", 2400) // 19 200 caracteres cada una: valen solas, juntas pasan de 40 KiB
	_, errs := tpl.Compose(Answers{"a": {big}, "b": {big}, "c": {big}})
	if errs[""] == "" {
		t.Fatalf("el cuerpo compuesto tiene tope: %v", errs)
	}
}

func TestDefaultTemplatesAreForms(t *testing.T) {
	list := DefaultTemplates()
	if len(list) != 3 {
		t.Fatalf("fábrica: %d", len(list))
	}
	got := map[string]Template{}
	for _, tpl := range list {
		if !tpl.Form || len(tpl.Fields) == 0 {
			t.Errorf("%s no es un formulario", tpl.Slug)
		}
		got[tpl.Slug] = tpl
	}
	if got["fallo"].Name != "Algo no funciona" || got["idea"].Kind != "idea" || got["pregunta"].Kind != "pregunta" {
		t.Fatalf("fábrica: %+v", got)
	}
}

func TestBuildCatalog(t *testing.T) {
	const d = ".jighub/ISSUE_TEMPLATE/"
	files := map[string][]byte{
		d + "a-md.md":     []byte("---\nname: Vieja\nlabels: bug\n---\n## Qué pasó\n"),
		d + "b-form.yml":  []byte(formOK),
		d + "c-rota.yml":  []byte("name: x\nbody:\n  - type: radio\n"),
		d + "b-form.yaml": []byte(formOK),
		d + "config.yml": []byte("blank_issues_enabled: false\ncontact_links:\n" +
			"  - name: Chat\n    url: https://chat.example.com/x\n    about: Para dudas rápidas\n" +
			"  - name: Malo\n    url: javascript:alert(1)\n" +
			"  - name: Sin url\n"),
	}
	paths := []string{d + "a-md.md", d + "b-form.yaml", d + "b-form.yml", d + "c-rota.yml", d + "config.yml"}
	cat := buildCatalog(paths, files)
	if cat.BlankEnabled {
		t.Fatal("config.yml desactiva los issues en blanco")
	}
	if len(cat.Templates) != 2 || cat.Templates[0].Slug != "a-md" || cat.Templates[0].Form || !cat.Templates[1].Form {
		t.Fatalf("plantillas: %+v", cat.Templates)
	}
	if len(cat.Links) != 1 || cat.Links[0].Name != "Chat" || cat.Links[0].About != "Para dudas rápidas" {
		t.Fatalf("enlaces: %+v", cat.Links)
	}
	var sources []string
	for _, w := range cat.Warnings {
		sources = append(sources, w.Source[len(d):])
	}
	if strings.Join(sources, ",") != "b-form.yml,c-rota.yml,config.yml" {
		t.Fatalf("avisos: %v", cat.Warnings)
	}

	// Todas inválidas: se ofrecen las de fábrica, y el aviso sigue.
	cat = buildCatalog([]string{d + "x.yml"}, map[string][]byte{d + "x.yml": []byte("name: x")})
	if len(cat.Templates) != 3 || len(cat.Warnings) != 1 || !cat.BlankEnabled {
		t.Fatalf("sin válidas: %d plantillas, %d avisos", len(cat.Templates), len(cat.Warnings))
	}
	// config.yml roto no cierra nada.
	cat = buildCatalog([]string{d + "config.yml"}, map[string][]byte{d + "config.yml": []byte("blank_issues_enabled: [no\n")})
	if !cat.BlankEnabled || len(cat.Warnings) != 1 || len(cat.Templates) != 3 {
		t.Fatalf("config rota: %+v", cat)
	}
}

// Casillas obligatorias una a una, valor inicial y el cuerpo de la vista previa.
func TestFormRequiredOptionsAndValues(t *testing.T) {
	src := "name: a\nbody:\n" +
		"  - type: input\n    id: v\n    label: Versión\n    value: \"@8\\u202e1\"\n    required: true\n" +
		"  - type: textarea\n    id: p\n    label: Pasos\n    value: |\n      1. Abro\n" +
		"  - type: dropdown\n    id: g\n    label: Gravedad\n    options: [Alta, Baja]\n    value: Baja\n" +
		"  - type: checkboxes\n    id: c\n    label: Antes\n    options:\n      - Probé\n      - label: Busqué\n        required: true\n      - label: Leí\n        required: false\n"
	tpl, probs := ParseForm("x", []byte(src))
	if len(probs) > 0 {
		t.Fatal(probs)
	}
	c := tpl.Fields[3]
	if len(c.Options) != 3 || !c.OptionRequired("Busqué") || c.OptionRequired("Probé") || c.OptionRequired("Leí") || c.Required {
		t.Fatalf("opciones: %+v", c)
	}
	first := tpl.InitialAnswers()
	if first["v"][0] != "@81" || first["p"][0] != "1. Abro" || first["g"][0] != "Baja" || len(first["c"]) != 0 {
		t.Fatalf("valores iniciales: %v", first)
	}
	if tpl.Fields[2].Untouched() != "Baja" || c.Untouched() != "- [ ] Probé\n- [ ] Busqué\n- [ ] Leí" {
		t.Fatalf("sin tocar: %q %q", tpl.Fields[2].Untouched(), c.Untouched())
	}

	// El servidor no rellena lo que no llega: el valor inicial es de la página.
	_, errs := tpl.Compose(Answers{"c": {"Probé"}})
	if errs["v"] == "" || errs["c"] != "Falta marcar «Busqué»." {
		t.Fatalf("obligatorios: %v", errs)
	}
	body, errs := tpl.Draft(Answers{"c": {"Probé"}})
	if len(errs) != 2 || !strings.Contains(body, "### Versión\n\n"+EmptyAnswer) || !strings.Contains(body, "- [x] Probé\n- [ ] Busqué") {
		t.Fatalf("vista previa: %v\n%s", errs, body)
	}
	if body, errs = tpl.Compose(Answers{"v": {"@82"}, "c": {"Busqué"}}); len(errs) > 0 || !strings.Contains(body, "- [x] Busqué") {
		t.Fatalf("completo: %v\n%s", errs, body)
	}

	for _, bad := range []struct{ name, src, want string }{
		{"value ajeno", "name: a\nbody:\n  - type: dropdown\n    id: x\n    label: A\n    options: [a]\n    value: b\n", "una de sus `options`"},
		{"value en casillas", "name: a\nbody:\n  - type: checkboxes\n    id: x\n    label: A\n    options: [a]\n    value: a\n", "no se usa en checkboxes"},
		{"value largo", "name: a\nbody:\n  - type: input\n    id: x\n    label: A\n    value: " + strings.Repeat("a", maxInputRunes+1) + "\n", "pasa de"},
		{"required en dropdown", "name: a\nbody:\n  - type: dropdown\n    id: x\n    label: A\n    options: [{label: a, required: true}]\n", "solo vale en checkboxes"},
		{"clave desconocida", "name: a\nbody:\n  - type: checkboxes\n    id: x\n    label: A\n    options: [{label: a, requerido: true}]\n", "cada opción es"},
		{"opción sin label", "name: a\nbody:\n  - type: checkboxes\n    id: x\n    label: A\n    options: [{required: true}]\n", "vacías o repetidas"},
		{"opciones sin lista", "name: a\nbody:\n  - type: checkboxes\n    id: x\n    label: A\n    options: hola\n", "una lista"},
	} {
		if _, probs := ParseForm("x", []byte(bad.src)); !strings.Contains(strings.Join(probs, " | "), bad.want) {
			t.Errorf("%s: esperaba «%s», salió %v", bad.name, bad.want, probs)
		}
	}
}

// buildCatalog arma el catálogo con los archivos ya leídos (ruta -> contenido); `paths` fija el orden.
func buildCatalog(paths []string, files map[string][]byte) Catalog {
	build := newCatalogBuilder()
	for _, path := range paths {
		build.add(path, files[path])
	}
	return build.catalog()
}
