package web_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"

	"jighub/internal/config"
)

const envio = "/orgs/equipo/auditoria/envio"

func altaHTTPS(dir string) url.Values {
	return url.Values{"tipo": {"https"}, "nombre": {"SIEM de prueba"}, "formato": {"jsonl"}, "url": {dir}, "token_destino": {"tok-muy-secreto"}}
}

func (e *env) texto(t *testing.T, query string) (v string) {
	t.Helper()
	if err := e.pl.QueryRow(context.Background(), query).Scan(&v); err != nil {
		t.Fatal(err)
	}
	return v
}

// Las pantallas de punta a punta: alta, clave enseñada una vez, prueba, cambios, lo descartado a la vista y quitar.
func TestPantallasDelEnvioDeAuditoria(t *testing.T) {
	var recibidas atomic.Int32
	receptor := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		recibidas.Add(1)
	}))
	defer receptor.Close()
	e := newEnv(t, func(c *config.Config) { c.WebhooksAllowPrivate = true })
	e.login(t)

	expect(t, e.get(t, envio), 200, "Todavía no hay destinos", "Añadir destino", `name="token_destino"`)
	expect(t, e.get(t, envio+"?tipo=s3"), 200, `name="cubo"`, `name="s3_secreto"`)
	expect(t, e.get(t, "/orgs/equipo/auditoria"), 200, envio)

	creado := expect(t, e.cpost(t, envio, altaHTTPS(receptor.URL)), 200, "Clave de firma", "SIEM de prueba")
	clave := regexp.MustCompile(`audsec_[A-Za-z0-9_-]+`).FindString(creado)
	if clave == "" {
		t.Fatal("no se enseñó la clave de firma")
	}
	expect(t, e.cpost(t, envio, url.Values{"tipo": {"s3"}, "nombre": {"Cubo"}, "url": {receptor.URL}, "cubo": {"auditoria"},
		"clave_id": {"AKIAIOSFODNN7EXAMPLE"}, "s3_secreto": {"clave-secreta-del-cubo"}}), http.StatusSeeOther)
	id := e.texto(t, `SELECT id::text FROM audit_streams WHERE kind = 'https'`)
	uno := envio + "/" + id

	for _, page := range []string{envio, uno} {
		b := expect(t, e.get(t, page), 200, "SIEM de prueba")
		for _, secreto := range []string{clave, "tok-muy-secreto", "clave-secreta-del-cubo"} {
			if strings.Contains(b, secreto) {
				t.Errorf("%s enseña una clave guardada", page)
			}
		}
	}

	expect(t, e.cpost(t, uno+"/prueba", nil), http.StatusSeeOther)
	if recibidas.Load() != 1 {
		t.Fatalf("la prueba no llegó: %d", recibidas.Load())
	}
	cambio := altaHTTPS(receptor.URL)
	cambio.Set("nombre", "SIEM nuevo")
	cambio.Del("token_destino")
	expect(t, e.cpost(t, uno, cambio), http.StatusSeeOther)
	expect(t, e.cpost(t, uno+"/estado", url.Values{"activo": {"no"}}), http.StatusSeeOther)
	expect(t, e.get(t, uno), 200, "SIEM nuevo", "Encender envío")

	e.sql(t, `UPDATE audit_streams SET dropped = 1200, dropped_at = now(), dropped_from = '2026-12-01 10:00+00', dropped_to = '2026-12-03 10:00+00',
		paused_at = now(), paused_reason = 'Lleva más de 24 horas fallando.' WHERE id = $1`, id)
	expect(t, e.get(t, uno), 200, "se descartó lo más antiguo: 1200 eventos", "Descartados", "Reanudar envío",
		"/orgs/equipo/auditoria?desde=2026-12-01&amp;hasta=2026-12-03")
	expect(t, e.get(t, envio), 200, "se descartó lo más antiguo")
	expect(t, e.get(t, "/orgs/equipo/auditoria?desde=2026-12-01&hasta=2026-12-03"), 200)
	expect(t, e.cpost(t, uno+"/reanudar", nil), http.StatusSeeOther)
	expect(t, e.cpost(t, uno+"/secreto", nil), 200, "Clave de firma")
	expect(t, e.cpost(t, uno+"/borrar", nil), http.StatusSeeOther)
	if n := e.cuenta(t, `SELECT count(*) FROM audit_streams WHERE id = $1`, id) + e.cuenta(t, `SELECT count(*) FROM audit_stream_queue WHERE stream_id = $1`, id); n != 0 {
		t.Fatalf("quedaron %d filas del destino quitado", n)
	}
	expect(t, e.get(t, "/orgs/equipo/auditoria?accion=audit_stream.created"), 200, "Añadió un destino para la auditoría")
}

// Sin permitir la red privada no se puede dar de alta un destino interno; y quien no es dueño ni administra no ve ni cambia nada.
func TestPermisosYDireccionesDelEnvioDeAuditoria(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	for _, dir := range []string{"https://127.0.0.1/x", "https://[::1]/x", "https://169.254.169.254/x", "https://10.1.2.3/x", "https://localhost/x", "http://siem.example.com/x"} {
		e.cpost(t, envio, altaHTTPS(dir))
	}
	if n := e.cuenta(t, `SELECT count(*) FROM audit_streams`); n != 0 {
		t.Fatalf("se guardaron %d destinos internos", n)
	}
	expect(t, e.cpost(t, envio, altaHTTPS("https://siem.example.com/logs")), 200, "Clave de firma")
	id := e.texto(t, `SELECT id::text FROM audit_streams`)

	// El de la instalación es de la administración, y no se alcanza por la dirección de una organización.
	if w := e.get(t, "/admin/auditoria/envio"); w.Code == 200 {
		t.Fatal("quien no administra ve el envío de la instalación")
	}
	e.sql(t, `UPDATE users SET is_instance_admin = true WHERE handle = 'ana'`)
	expect(t, e.get(t, "/admin/auditoria/envio"), 200, "Todavía no hay destinos")
	expect(t, e.cpost(t, "/admin/auditoria/envio", altaHTTPS("https://siem.example.com/todo")), 200, "Clave de firma")
	global := e.texto(t, `SELECT id::text FROM audit_streams WHERE org_id IS NULL`)
	expect(t, e.get(t, envio+"/"+global), http.StatusNotFound)
	expect(t, e.get(t, "/admin/auditoria/envio/"+id), http.StatusNotFound)

	e.addUser(t, "beto", "reader", false)
	e.cookie = e.loginAs(t, "beto")
	for _, p := range []string{envio, envio + "/" + id, "/admin/auditoria/envio"} {
		if w := e.get(t, p); w.Code == 200 || strings.Contains(body(w), "siem.example.com") {
			t.Errorf("GET %s: %d", p, w.Code)
		}
	}
	for _, p := range []string{envio, envio + "/" + id, envio + "/" + id + "/borrar", envio + "/" + id + "/prueba", "/admin/auditoria/envio/" + global + "/borrar"} {
		if w := e.cpost(t, p, altaHTTPS("https://otro.example.com/x")); w.Code != http.StatusForbidden && w.Code != http.StatusNotFound {
			t.Errorf("POST %s: %d", p, w.Code)
		}
	}
	if n := e.cuenta(t, `SELECT count(*) FROM audit_streams WHERE url LIKE 'https://siem.example.com/%'`); n != 2 {
		t.Fatalf("los destinos cambiaron: %d", n)
	}
}
