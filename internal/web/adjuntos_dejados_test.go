package web_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// Lo dejado se enseña como los demás textos: a quien no es miembro no le llega lo que parece una clave, ni en el texto de un
// Markdown o de otro archivo de texto ni en un nombre, ni en las páginas del cambio y del pedido ni por la API. La descarga
// entrega el archivo original.
func TestLoDejadoVaTapadoComoLosDemasTextos(t *testing.T) {
	w := newWikiEnv(t)
	w.as(w.ana)
	expect(t, w.cpost(t, issuesDeJig, url.Values{"titulo": {"Uno"}, "body": {"texto"}}), http.StatusSeeOther)
	w.sql(t, `INSERT INTO trunk_index (project_id, tx, parent, kind, agent, human, motive, task, folder, files, has_notes, landed_at)
		VALUES ($1, 1, 0, 'land', 'robot', 'ana', 'motivo', 't', 'f', 1, false, now()) ON CONFLICT DO NOTHING`, w.project.ID)

	clave := "ghp_" + strings.Repeat("Zq7Rm2", 6) // inventada
	texto := []byte("# Informe\n\nSe usó " + clave + " al comprobarlo\n")
	dejar := func(ancla, nombre string) string {
		id := w.text(t, `INSERT INTO request_files (project_id, `+ancla+`, name, bytes, created_by_name, agent)
			VALUES ($1, 1, $2, $3, 'robot', true) RETURNING id::text`, w.project.ID, nombre, len(texto))
		w.sql(t, `INSERT INTO request_file_versions (file_id, project_id, rev, data, by_name) VALUES ($1::uuid, $2, 1, $3, 'robot')`,
			id, w.project.ID, texto)
		return id
	}
	id := dejar("change_tx", "informe.md")
	dejar("issue_number", "informe.md")
	nombre := clave + ".log"
	log := dejar("change_tx", nombre)
	dejar("issue_number", nombre)

	paginas := []string{"/equipo/jig/cambio/1", "/equipo/jig/pedido/1"}
	for _, pagina := range paginas {
		expect(t, w.get(t, pagina), http.StatusOK, "Se usó "+clave, nombre)
	}
	for who, cookie := range map[string]*http.Cookie{"quien no es miembro": w.leo, "sin sesión": nil} {
		w.as(cookie)
		for _, pagina := range paginas {
			if got := expect(t, w.get(t, pagina), http.StatusOK, "al comprobarlo"); strings.Contains(got, "ghp_") {
				t.Errorf("%s: %s enseña la clave de un adjunto", who, pagina)
			}
		}
	}
	w.as(nil)
	const api = "/api/v1/projects/equipo/jig/"
	for ruta, hay := range map[string]string{
		"request-files/" + id:   "al comprobarlo",
		"request-files/" + log:  "al comprobarlo",
		"auto-requests/1/files": "informe.md",
		"requests/1/files":      "informe.md",
		"requests/1":            "informe.md",
	} {
		if got := expect(t, w.get(t, api+ruta), http.StatusOK, hay); strings.Contains(got, "ghp_") {
			t.Errorf("la API devuelve la clave en %s: %s", ruta, got)
		}
	}
	for _, original := range []string{id, log} {
		expect(t, w.get(t, "/equipo/jig/pedido-archivo/"+original), http.StatusOK, clave)
	}
}
