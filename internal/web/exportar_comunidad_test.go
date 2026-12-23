package web_test

import (
	"net/url"
	"strings"
	"testing"
)

// La exportación del proyecto lleva la historia de cada página de la wiki que se puede leer; una versión eliminada para
// siempre va sin texto ni motivo y de una página borrada no va nada.
func TestExportarProyectoLlevaLaHistoriaDeLaWiki(t *testing.T) {
	e := exportEnv(t)
	w := &wikiEnv{env: e}
	w.create(t, "Guia", "primera-redaccion", "motivo-inicial")
	w.create(t, "Vieja", "texto-de-la-borrada", "")
	first := w.rev(t, "guia")
	expect(t, w.cpost(t, wikiBase+"/guia", w.seen(t, "guia", url.Values{"titulo": {"Guia"}, "texto": {"segunda-redaccion"}, "motivo": {"corrige"}})), 303)
	e.sql(t, `UPDATE wiki_pages SET deleted_at = now() WHERE slug = 'vieja'`)

	files := e.bajarExportacion(t, e.pedirExportacion(t))
	for _, want := range []string{"segunda-redaccion", "primera-redaccion", "motivo-inicial", "corrige"} {
		if !strings.Contains(files["wiki/historial/guia.jsonl"], want) {
			t.Errorf("a la historia le falta %q: %q", want, files["wiki/historial/guia.jsonl"])
		}
	}
	if _, ok := files["wiki/historial/vieja.jsonl"]; ok {
		t.Error("de una página borrada no va la historia")
	}

	e.sql(t, `UPDATE conv_revisions SET body = '', purged_at = now()
		WHERE comment_id = (SELECT comment_id FROM wiki_pages WHERE slug = 'guia') AND rev = $1::text::integer`, first)
	files = e.bajarExportacion(t, e.pedirExportacion(t))
	history := files["wiki/historial/guia.jsonl"]
	if !strings.Contains(history, "segunda-redaccion") || !strings.Contains(history, `"con_texto":false`) {
		t.Errorf("historia tras eliminar una versión: %q", history)
	}
	for _, no := range []string{"primera-redaccion", "motivo-inicial", "texto-de-la-borrada"} {
		for name, content := range files {
			if strings.Contains(content, no) {
				t.Errorf("%s lleva %q", name, no)
			}
		}
	}
}

// «Descargar tus datos» dice lo que se sigue y se silencia, lo fijado y cómo se te ve en tus organizaciones.
func TestDescargarMisDatosLlevaLoDeComunidad(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	e.sql(t, `UPDATE org_members SET concealed = true WHERE user_id = (SELECT id FROM users WHERE handle = 'ana')`)
	e.sql(t, `INSERT INTO conv_subscriptions (project_id, subject_kind, subject_key, user_id, state, reason)
		SELECT p.id, 'discussion', '7', u.id, 'muted', 'manual' FROM projects p, users u WHERE p.slug = 'jig' AND u.handle = 'ana'`)
	e.sql(t, `INSERT INTO profile_pins (owner_user_id, project_id, position)
		SELECT u.id, p.id, 0 FROM projects p, users u WHERE p.slug = 'jig' AND u.handle = 'ana'`)
	expect(t, e.get(t, "/ajustes/datos/descargar"), 200, "issues_y_discusiones_que_sigues_o_silenciaste", "silenciada",
		"proyectos_fijados_en_tu_perfil", "oculta_en_su_pagina", "en_tu_perfil", "sin_correo_para")
}

// Las listas salen con sus proyectos, la encuesta propia con sus opciones, el reporte dice sobre qué clase de cosa era y van lo
// visto y el patrocinio.
func TestDescargarMisDatosLlevaListasEncuestasYVistos(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	e.sql(t, `INSERT INTO project_lists (user_id, slug, name) SELECT id, 'para-leer', 'para-leer' FROM users WHERE handle = 'ana'`)
	e.sql(t, `INSERT INTO project_list_items (list_id, project_id)
		SELECT l.id, p.id FROM project_lists l, projects p WHERE l.slug = 'para-leer' AND p.slug = 'jig'`)
	e.sql(t, `INSERT INTO discussion_categories (project_id, slug, name) SELECT id, 'sondeos', 'Sondeos' FROM projects WHERE slug = 'jig'`)
	e.sql(t, `INSERT INTO discussions (project_id, number, category_id, title, author_id, author_name)
		SELECT c.project_id, 71, c.id, 'cual', u.id, 'ana' FROM discussion_categories c, users u WHERE c.slug = 'sondeos' AND u.handle = 'ana'`)
	e.sql(t, `INSERT INTO discussion_poll_options (discussion_id, position, label) SELECT id, 1, 'opcion-propia' FROM discussions WHERE number = 71`)
	e.sql(t, `INSERT INTO reports (reporter_id, target_kind, target_id, target_label, reason)
		SELECT id, 'project', 'x', 'nombre-de-lo-reportado', 'spam' FROM users WHERE handle = 'ana'`)
	e.sql(t, `INSERT INTO notification_prefs (user_id, report_seen) SELECT id, '{"novedades":"2026-12-23"}' FROM users WHERE handle = 'ana'
		ON CONFLICT (user_id) DO UPDATE SET report_seen = EXCLUDED.report_seen`)
	e.sql(t, `INSERT INTO conversation_visits (user_id, project_id, subject_kind, subject_key)
		SELECT u.id, p.id, 'discussion', '71' FROM projects p, users u WHERE p.slug = 'jig' AND u.handle = 'ana'`)
	e.sql(t, `INSERT INTO sponsor_profiles (user_id, headline) SELECT id, 'titular-propio' FROM users WHERE handle = 'ana'`)
	out := expect(t, e.get(t, "/ajustes/datos/descargar"), 200, "proyectos_en_tus_listas", "para-leer", "opcion-propia", "sobre",
		"las novedades de jighub", "conversaciones_visitadas", "titular-propio", "patrocinios_que_hiciste")
	if strings.Contains(out, "nombre-de-lo-reportado") {
		t.Error("la descarga no lleva el nombre de lo reportado")
	}
}
