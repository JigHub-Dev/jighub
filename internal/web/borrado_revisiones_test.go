package web_test

import (
	"context"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

var reviewForm = regexp.MustCompile(`action="(/equipo/jig/revision/[0-9a-f-]{36}/eliminar)"`)

// El resumen de una revisión se elimina como un título: quien lo escribió, solo; lo ajeno, entre dos. Se va de la fila, de la
// línea de tiempo y de los avisos, y queda quién y cuándo.
func TestEliminarElResumenDeUnaRevision(t *testing.T) {
	m := newModEnv(t)
	dora := segundaPersona(t, m)
	const secret = "zzclaveenrevision"
	base := "/equipo/jig/cambio/2"
	expect(t, dora.cpost(t, base+"/revision", url.Values{"estado": {"concern"}, "body": {"la clave es " + secret}}), 303)

	found := reviewForm.FindStringSubmatch(expect(t, dora.get(t, base+"/revision"), 200, secret, "Eliminar el texto"))
	if found == nil {
		t.Fatal("falta el formulario")
	}
	action := found[1]
	form := url.Values{"campo": {"body"}, "confirmar": {"si"}}
	if strings.Contains(body(m.other.get(t, base+"/revision")), "/eliminar") {
		t.Error("quien no modera ni lo escribió no ve el formulario")
	}
	m.other.cpost(t, action, form)
	expect(t, dora.get(t, base+"/revision"), 200, secret)

	// Quien modera lo pide y no se elimina nada.
	expect(t, m.owner.get(t, base+"/revision"), 200, "Pedir que se elimine el texto")
	m.owner.sql(t, `UPDATE sessions SET confirmed_at = now(), confirmed_method = 'totp'`)
	expect(t, m.owner.cpost(t, action, form), 303)
	expect(t, m.owner.get(t, base+"/revision"), 200, secret, "Eliminación pedida por ana")
	expect(t, m.owner.get(t, "/equipo/jig/eliminaciones"), 200, "El resumen de una revisión")

	expect(t, dora.cpost(t, action, form), 303)
	after := expect(t, dora.get(t, base+"/revision"), 200, "Texto eliminado")
	if strings.Contains(after, secret) || strings.Contains(after, action) {
		t.Errorf("sigue el texto o el formulario: %.600s", after)
	}
	if strings.Contains(body(dora.get(t, base)), secret) {
		t.Error("el texto sigue en la línea de tiempo")
	}
	ctx := context.Background()
	for what, query := range map[string]string{
		"la fila":    `SELECT count(*) FROM land_reviews WHERE body LIKE '%' || $1 || '%'`,
		"los avisos": `SELECT count(*) FROM conv_notices WHERE excerpt LIKE '%' || $1 || '%'`,
		"eventos":    `SELECT count(*) FROM conv_events WHERE data::text LIKE '%' || $1 || '%'`,
		"auditoría":  `SELECT count(*) FROM audit_events a WHERE a::text LIKE '%' || $1 || '%'`,
	} {
		var n int
		if err := m.pool(t).QueryRow(ctx, query, secret).Scan(&n); err != nil || n != 0 {
			t.Errorf("%s: %d %v", what, n, err)
		}
	}
	var by string
	if err := m.pool(t).QueryRow(ctx, `SELECT body_purged_by FROM land_reviews WHERE body_purged_at IS NOT NULL`).Scan(&by); err != nil || by != "dora" {
		t.Errorf("rastro: %q %v", by, err)
	}
}

// Eliminar la versión de la descripción de una discusión convertida quita también la copia del issue.
func TestEliminarAlcanzaLaCopiaDelIssueConvertido(t *testing.T) {
	e, _, _ := discEnv(t)
	const secret = "zzclaveconvertida"
	openDisc(t, e, "ideas", "Una idea", "la clave es "+secret, nil)
	expect(t, e.cpost(t, "/equipo/jig/discusiones/1/convertir", url.Values{}), 303)
	d := mustDisc(t, e, 1)
	if d.ConvertedIssue == nil {
		t.Fatal("no se convirtió")
	}
	ctx := context.Background()
	var id string
	if err := e.pool(t).QueryRow(ctx, `SELECT id::text FROM conv_comments WHERE subject_kind = 'discussion' AND role = 'description'`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	com := "/equipo/jig/comentarios/" + id
	expect(t, e.cpost(t, com+"/editar", url.Values{"body": {"sin clave"}}), 303)
	found := versionForm.FindStringSubmatch(body(e.get(t, com+"/historial")))
	if found == nil {
		t.Fatal("falta el formulario de la versión")
	}
	expect(t, e.cpost(t, found[1], url.Values{"confirmar": {"si"}}), 303)

	issue := "/equipo/jig/issues/" + strconv.Itoa(int(*d.ConvertedIssue))
	if page := body(e.get(t, issue)); strings.Contains(page, secret) {
		t.Error("el texto sigue en el issue")
	}
	var n int
	if err := e.pool(t).QueryRow(ctx, `SELECT count(*) FROM conv_comments WHERE subject_kind = 'issue' AND role = 'description' AND body LIKE '*(texto eliminado)*%'`).Scan(&n); err != nil || n != 1 {
		t.Errorf("la copia: %d %v", n, err)
	}
}

var summaryForm = regexp.MustCompile(`action="(/equipo/jig/cambio/2/resumenes/[0-9]+/eliminar)"`)

// El resumen de una revisión por lotes sin resultado solo vive en la línea de tiempo: se elimina con las mismas reglas.
func TestEliminarElResumenDeUnaRevisionPorLotes(t *testing.T) {
	m := newModEnv(t)
	dora := segundaPersona(t, m)
	const secret = "zzclaveenlote"
	base := "/equipo/jig/cambio/2"
	line := url.Values{"body": {"un comentario"}, "path": {"a.go"}, "side": {"new"}, "line": {"1"}, "pendiente": {"1"}}
	expect(t, dora.cpost(t, base+"/comentarios", line), 303)
	expect(t, dora.cpost(t, base+"/revision/lote/enviar", url.Values{"estado": {"comment"}, "body": {"la clave es " + secret}}), 303)

	found := summaryForm.FindStringSubmatch(expect(t, dora.get(t, base), 200, secret))
	if found == nil {
		t.Fatal("falta el formulario")
	}
	action := found[1]
	form := url.Values{"confirmar": {"si"}}
	m.other.cpost(t, action, form)
	expect(t, dora.get(t, base), 200, secret)

	// Quien modera lo pide y no se elimina nada; lo confirma quien lo escribió.
	m.owner.sql(t, `UPDATE sessions SET confirmed_at = now(), confirmed_method = 'totp'`)
	expect(t, m.owner.cpost(t, action, form), 303)
	expect(t, m.owner.get(t, base), 200, secret)
	expect(t, m.owner.get(t, "/equipo/jig/eliminaciones"), 200, "El resumen de una revisión")
	expect(t, dora.cpost(t, action, form), 303)
	after := expect(t, dora.get(t, base), 200, "(texto eliminado)")
	if strings.Contains(after, secret) || strings.Contains(after, action) {
		t.Errorf("sigue el texto o el formulario: %.600s", after)
	}
	ctx := context.Background()
	for what, query := range map[string]string{
		"los avisos": `SELECT count(*) FROM conv_notices WHERE excerpt LIKE '%' || $1 || '%'`,
		"eventos":    `SELECT count(*) FROM conv_events WHERE data::text LIKE '%' || $1 || '%'`,
		"auditoría":  `SELECT count(*) FROM audit_events a WHERE a::text LIKE '%' || $1 || '%'`,
	} {
		var n int
		if err := m.pool(t).QueryRow(ctx, query, secret).Scan(&n); err != nil || n != 0 {
			t.Errorf("%s: %d %v", what, n, err)
		}
	}
}

// Lo escrito al resolver un reparo es de quien lo resolvió: lo elimina solo, y el reparo de otra persona se queda.
func TestEliminarComoSeResolvioUnReparo(t *testing.T) {
	m := newModEnv(t)
	dora := segundaPersona(t, m)
	const secret = "zzclaveresuelta"
	ctx := context.Background()
	base := "/equipo/jig/cambio/2"
	expect(t, m.owner.cpost(t, base+"/revision", url.Values{"estado": {"concern"}, "body": {"falta la prueba"}}), 303)
	var id string
	if err := m.pool(t).QueryRow(ctx, `SELECT id::text FROM land_reviews`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	expect(t, dora.cpost(t, "/equipo/jig/revision/"+id+"/resolver", url.Values{"resolucion": {"la clave es " + secret}}), 303)

	action := "/equipo/jig/revision/" + id + "/eliminar"
	expect(t, dora.get(t, base+"/revision"), 200, secret, action)
	expect(t, dora.cpost(t, action, url.Values{"campo": {"resolution"}, "confirmar": {"si"}}), 303)
	if after := expect(t, dora.get(t, base+"/revision"), 200, "falta la prueba"); strings.Contains(after, secret) {
		t.Errorf("sigue la resolución: %.600s", after)
	}
	var n int
	if err := m.pool(t).QueryRow(ctx, `SELECT count(*) FROM land_reviews WHERE resolution = '' AND resolution_purged_by = 'dora' AND body <> '' AND body_purged_at IS NULL`).Scan(&n); err != nil || n != 1 {
		t.Errorf("rastro: %d %v", n, err)
	}
}
