package web_test

import (
	"net/http"
	"net/url"
	"regexp"
	"testing"
)

// campos son los valores, en orden, de los campos ocultos (o de texto) con ese nombre.
func campos(page, name string) []string {
	var out []string
	for _, m := range regexp.MustCompile(`name="`+name+`" value="([^"]*)"`).FindAllStringSubmatch(page, -1) {
		out = append(out, m[1])
	}
	return out
}

func campo(t *testing.T, page, name string) string {
	t.Helper()
	v := campos(page, name)
	if len(v) == 0 {
		t.Fatalf("la página no lleva el campo %q", name)
	}
	return v[0]
}

// Dos personas con «Editar las notas» abierto: cada una escribe solo lo que cambió, y sobre lo mismo se avisa.
func TestEditarUnaVersionNoPisaLoDeOtra(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	expect(t, e.postForm(t, "/equipo/jig/versiones", url.Values{"etiqueta": {"v0.1"}, "titulo": {"Primera"}, "notas": {"Notas."}, "cambio": {"2"}, "accion": {"borrador"}}), http.StatusSeeOther)
	const at = "/equipo/jig/versiones/v0.1"
	opened := expect(t, e.get(t, at), 200)
	send := func(title, notes string) url.Values {
		return url.Values{"titulo": {title}, "notas": {notes}, "titulo_antes": {campo(t, opened, "titulo_antes")},
			"notas_antes": {campo(t, opened, "notas_antes")}, "preliminar_antes": {campo(t, opened, "preliminar_antes")}}
	}
	expect(t, e.postForm(t, at+"/editar", send("Primera", "Notas nuevas.")), http.StatusSeeOther)
	expect(t, e.postForm(t, at+"/editar", send("Otro título", "Notas.")), http.StatusSeeOther)
	expect(t, e.get(t, at), 200, `value="Otro título"`, ">Notas nuevas.</textarea>")
	expect(t, e.postForm(t, at+"/editar", send("Primera", "Las mías.")), http.StatusConflict, "cambió las notas")
	expect(t, e.get(t, at), 200, `value="Otro título"`, ">Notas nuevas.</textarea>")
}

// «Actualizar» no pisa la descripción que otra persona cambió, y cada archivo conserva sus saltos de línea.
func TestActualizarConservaDescripcionYSaltos(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	// El navegador manda siempre CRLF: el campo «eol» dice cómo estaba cada archivo.
	const crlf, lf = "\r\nuno\r\ndos\r\n", "a\r\nb\r\n"
	expect(t, e.postForm(t, "/equipo/jig/propuestas", url.Values{"titulo": {"Saltos"}, "descripcion": {"Original."}, "modo": {"archivo"},
		"ruta": {"docs/guia.md", "docs/lf.md", ""}, "contenido": {crlf, lf, ""}, "eol": {"crlf", "", ""}}), http.StatusSeeOther)
	const at = "/equipo/jig/propuestas/1"
	form := func() string { return expect(t, e.get(t, at+"/actualizar"), 200) }
	send := func(page, desc, second string) url.Values {
		return url.Values{"version": {campo(t, page, "version")}, "base": {campo(t, page, "base")}, "titulo": {"Saltos"}, "titulo_antes": {"Saltos"},
			"descripcion": {desc}, "descripcion_antes": {campo(t, page, "descripcion_antes")}, "modo": {"archivo"},
			"ruta": {"docs/guia.md", "docs/lf.md", ""}, "contenido": {crlf, second, ""}, "eol": campos(page, "eol")}
	}
	describe := func(body string) {
		t.Helper()
		expect(t, e.postForm(t, at+"/descripcion", url.Values{"body": {body}}), http.StatusSeeOther)
	}

	opened := form()
	if got := campos(opened, "eol"); len(got) != 3 || got[0] != "crlf" || got[1] != "lf" {
		t.Fatalf("saltos tras crear: %q", got)
	}
	describe("De otra persona.")
	expect(t, e.postForm(t, at+"/actualizar", send(opened, "Original.", "c\r\n")), http.StatusSeeOther)
	opened = form()
	expect(t, e.get(t, at+"/actualizar"), 200, ">De otra persona.</textarea>", "spellcheck=\"false\">\n"+crlf+"</textarea>", "spellcheck=\"false\">\nc\n</textarea>")

	describe("Otra vez de otra.")
	rejected := expect(t, e.postForm(t, at+"/actualizar", send(opened, "La mía.", "d\r\n")), http.StatusUnprocessableEntity, "cambió la descripción")
	expect(t, e.get(t, at+"/actualizar"), 200, ">Otra vez de otra.</textarea>")
	// Volver a enviar el formulario que devolvió el rechazo la reemplaza.
	expect(t, e.postForm(t, at+"/actualizar", send(rejected, "La mía.", "d\r\n")), http.StatusSeeOther)
	expect(t, e.get(t, at+"/actualizar"), 200, ">La mía.</textarea>")
}

// Dos con «Cambiar el título» abierto sobre la misma propuesta: el segundo no pisa el del primero.
func TestCambiarElTituloDeUnaPropuestaNoPisaElDeOtro(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	expect(t, e.postForm(t, "/equipo/jig/propuestas", url.Values{"titulo": {"Original"}, "modo": {"archivo"},
		"ruta": {"docs/pisado.md"}, "contenido": {"x\n"}, "eol": {""}}), http.StatusSeeOther)
	const at = "/equipo/jig/propuestas/1"
	seen := campo(t, expect(t, e.get(t, at), 200), "titulo_antes")
	save := func(title string) url.Values { return url.Values{"titulo": {title}, "titulo_antes": {seen}} }
	expect(t, e.postForm(t, at+"/titulo", save("De la primera")), http.StatusSeeOther)
	expect(t, e.postForm(t, at+"/titulo", save("De la segunda")), http.StatusConflict, "Alguien lo cambió")
	expect(t, e.get(t, at), 200, `value="De la primera"`)
}
