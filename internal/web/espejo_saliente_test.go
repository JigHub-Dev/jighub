package web_test

import (
	"context"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Espejo saliente (docs/diseno/ESPEJO-SALIENTE.md): la pantalla pide identidad confirmada, es de mantenedores y no enseña el token.
func TestEnvioAGit(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	svc := e.withOnboarding(t)
	svc.PushAllowPrivate = true
	svc.EnqueuePushMirror = func(context.Context, pgx.Tx, uuid.UUID) error { return nil }
	const path, token = "/equipo/jig/ajustes/envio", "s3creto-de-prueba"
	form := url.Values{"url": {"http://127.0.0.1:9/x/copia.git"}, "rama": {"main"}, "token": {token}}
	saved := func() int { return e.cuenta(t, `SELECT count(*) FROM project_push_mirrors`) }
	// Sin nada con que confirmar no hay puerta (TestSinFactoresNoHayNadaQueConfirmar): la cuenta necesita un factor.
	e.activarTOTP(t)

	// Con una versión ya publicada se pregunta si etiquetarla, y de entrada no.
	ctx := context.Background()
	if _, err := e.pl.Exec(ctx, `INSERT INTO releases (project_id, trunk, tag, tx, title, state, created_by, published_at)
		SELECT p.id, 'principal', 'v1', 1, 'v1', 'published', 'ana', now() FROM projects p JOIN organizations o ON o.id = p.org_id WHERE o.slug = 'equipo' AND p.slug = 'jig'`); err != nil {
		t.Fatal(err)
	}
	expect(t, e.get(t, path), 200, "sale de esta instalación", "Envío a git", `name="etiquetas" value="nuevas" checked`, "También las ya publicadas (1)")

	recent := e.cookie

	e.addUser(t, "beto", "reader", false)
	e.cookie = e.sesionSinConfirmar(t, "beto")
	if w := e.get(t, path); w.Code != 403 && w.Code != 404 {
		t.Errorf("un lector no ve el envío: %d", w.Code)
	}

	e.cookie = recent
	expect(t, e.cpost(t, path, form), 303)
	if saved() != 1 {
		t.Fatal("no se guardó el destino")
	}
	page := expect(t, e.get(t, path), 200, "Apagar el envío", "Reintentar", "copia.git")
	if strings.Contains(page, token) {
		t.Error("la página enseña el token")
	}

	// Las publicadas antes no salen solas: hay un botón que dice cuántas son.
	expect(t, e.get(t, path), 200, "Versiones publicadas antes que no se han etiquetado en el destino: 1.", "Etiquetar las anteriores", "disparar automatizaciones")
	expect(t, e.cpost(t, path+"/reintentar", url.Values{"etiquetas": {"anteriores"}}), 303)
	if page := body(e.get(t, path)); strings.Contains(page, "Etiquetar las anteriores") {
		t.Error("el botón sigue tras pedirlas")
	}

	// Un fallo pasajero dice cuándo se vuelve a probar solo.
	if _, err := e.pl.Exec(context.Background(), `UPDATE project_push_mirrors SET status = 'activo', error = 'no responde', failures = 3, next_run_at = now() + interval '8 minutes'`); err != nil {
		t.Fatal(err)
	}
	expect(t, e.get(t, path), 200, "El próximo intento automático es en 8 min.")

	// Las versiones sin etiqueta en el destino, cuál y por qué.
	if _, err := e.pl.Exec(context.Background(), `UPDATE project_push_mirrors SET tags_skipped =
		'[{"tag":"v1.2","why":"ya_existe","here":"aaaaaaaaaaaaaaaa","there":"bbbbbbbbbbbbbbbb"},{"tag":"v2.0","why":"otro_tronco"}]'`); err != nil {
		t.Fatal(err)
	}
	expect(t, e.get(t, path), 200, "v1.2", "en otra confirmación (bbbbbbbbbb; aquí es aaaaaaaaaa)", "v2.0", "se cortó en otro tronco")

	// Si el destino divergió, dice a qué confirmación devolver la rama.
	const head = "0123456789abcdef0123456789abcdef01234567"
	if _, err := e.pl.Exec(context.Background(), `UPDATE project_push_mirrors SET status = 'pausado', pause_reason = 'destino_divergio', last_tx = 3, last_head = $1`, head); err != nil {
		t.Fatal(err)
	}
	expect(t, e.get(t, path), 200, head)

	// Con la instalación apagada se sigue pudiendo apagar, y después la opción no aparece.
	svc.PushMirrorOff = true
	expect(t, e.get(t, path), 200, "Apagar el envío")
	expect(t, e.cpost(t, path+"/apagar", url.Values{}), 303)
	if saved() != 0 {
		t.Fatal("apagar no borró el destino")
	}
	if w := e.get(t, path); w.Code != 404 {
		t.Errorf("sin envío en la instalación: %d", w.Code)
	}
	if b := body(e.get(t, "/equipo/jig/ajustes")); strings.Contains(b, "Envío a git") {
		t.Error("la pestaña sigue apareciendo")
	}
}
