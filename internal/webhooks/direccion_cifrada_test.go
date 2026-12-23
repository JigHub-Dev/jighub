package webhooks_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/db"
	"jighub/internal/rotarsecreto"
	"jighub/internal/secretbox"
	"jighub/internal/store"
	"jighub/internal/webhooks"
)

var (
	claveDePrueba = []byte("0123456789abcdef0123456789abcdef")
	otraClave     = []byte("fedcba9876543210fedcba9876543210")
)

func stored(t *testing.T, e env, id uuid.UUID) (string, []byte) {
	t.Helper()
	w, err := e.q.GetWebhook(e.ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	return w.Url, w.UrlSealed
}

func opened(t *testing.T, key []byte, id uuid.UUID, sealed []byte) string {
	t.Helper()
	b, err := secretbox.Open(key, "webhook-url:"+id.String(), sealed)
	if err != nil {
		t.Fatalf("no abre: %v", err)
	}
	return string(b)
}

func exec(t *testing.T, e env, sql string, args ...any) {
	t.Helper()
	if _, err := e.pool.Exec(e.ctx, sql, args...); err != nil {
		t.Fatal(err)
	}
}

// enClaro deja webhooks como los guardaba la versión anterior: dirección en `url` y sin copia cifrada.
func enClaro(t *testing.T, e env, n int) []uuid.UUID {
	t.Helper()
	secreto, err := secretbox.Seal(claveDePrueba, "webhook-secret", []byte("whsec_x"))
	if err != nil {
		t.Fatal(err)
	}
	var ids []uuid.UUID
	for i := range n {
		w, err := e.q.InsertWebhook(e.ctx, store.InsertWebhookParams{OrgID: e.org.ID, Name: "w", Url: direccion(i),
			Format: "json", Events: []string{"*"}, SecretSealed: secreto, Labels: []string{}, Paths: []string{}})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, w.ID)
	}
	return ids
}

func direccion(i int) string { return fmt.Sprintf("https://example.com/h/secreto-%d", i) }

func cifrar(e env, clave []byte) error {
	return db.Migrate(e.ctx, e.pool, webhooks.PasoDirecciones(func() ([]byte, error) { return clave, nil }))
}

// intactas comprueba que el paso fallido no dejó nada a medias.
func intactas(t *testing.T, e env, ids []uuid.UUID) {
	t.Helper()
	for i, id := range ids {
		if url, sealed := stored(t, e, id); url != direccion(i) || sealed != nil {
			t.Fatalf("fila %d cambiada: %q (%d bytes cifrados)", i, url, len(sealed))
		}
	}
}

func TestCifraLasDireccionesQueHabia(t *testing.T) {
	e := setup(t)
	ids := enClaro(t, e, 30)
	if err := cifrar(e, claveDePrueba); err != nil {
		t.Fatal(err)
	}
	for i, id := range ids {
		url, sealed := stored(t, e, id)
		if url != "" || opened(t, claveDePrueba, id, sealed) != direccion(i) || bytes.Contains(sealed, []byte("secreto-")) {
			t.Fatalf("fila %d: %q", i, url)
		}
		if w, err := e.q.GetWebhook(e.ctx, id); err != nil || w.UrlHost != "example.com" {
			t.Fatalf("fila %d, máquina: %q %v", i, w.UrlHost, err)
		}
	}
	// Repetirlo no toca nada, y ni siquiera pide la clave.
	_, before := stored(t, e, ids[0])
	err := db.Migrate(e.ctx, e.pool, webhooks.PasoDirecciones(func() ([]byte, error) { return nil, errors.New("no hacía falta") }))
	if err != nil {
		t.Fatal(err)
	}
	if _, after := stored(t, e, ids[0]); !bytes.Equal(before, after) {
		t.Fatal("repetir volvió a cifrar")
	}
}

// Si una sola no se descifra igual, se deshace todo, también las que ya estaban cifradas en la misma transacción.
func TestSiUnaFallaNoCambiaNada(t *testing.T) {
	e := setup(t)
	ids := enClaro(t, e, 5)
	exec(t, e, `CREATE FUNCTION estropear() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN
			IF OLD.url LIKE '%secreto-3' AND NEW.url_sealed IS NOT NULL THEN NEW.url_sealed := NEW.url_sealed || '\x00'::bytea; END IF;
			RETURN NEW;
		END $$`)
	exec(t, e, "CREATE TRIGGER estropear BEFORE UPDATE ON webhooks FOR EACH ROW EXECUTE FUNCTION estropear()")
	err := cifrar(e, claveDePrueba)
	if err == nil || strings.Contains(err.Error(), "secreto-") || strings.Contains(err.Error(), "example.com") {
		t.Fatalf("error: %v", err)
	}
	intactas(t, e, ids)
	exec(t, e, "DROP TRIGGER estropear ON webhooks")
	if err := cifrar(e, claveDePrueba); err != nil {
		t.Fatal(err)
	}
}

// Una restauración sin la clave original: ni se inventa una nueva ni se toca nada.
func TestSinLaClaveNoCambiaNada(t *testing.T) {
	e := setup(t)
	ids := enClaro(t, e, 3)
	dir := t.TempDir()
	err := db.Migrate(e.ctx, e.pool, webhooks.PasoDirecciones(func() ([]byte, error) { return secretbox.LoadExistingMasterKey("", dir) }))
	if !errors.Is(err, secretbox.ErrSinClave) || strings.Contains(err.Error(), "secreto-") {
		t.Fatalf("sin clave: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "secret.key")); !os.IsNotExist(err) {
		t.Fatalf("generó una clave: %v", err)
	}
	intactas(t, e, ids)
	if err := cifrar(e, otraClave); err == nil || !strings.Contains(err.Error(), "no es la de esta instalación") {
		t.Fatalf("clave equivocada: %v", err)
	}
	intactas(t, e, ids)
}

// Con otro proceso atendiendo no se vacía la columna que quizá esté leyendo.
func TestNoSeCifraConOtroAtendiendo(t *testing.T) {
	e := setup(t)
	ids := enClaro(t, e, 2)
	otro, parar := context.WithCancel(e.ctx)
	if err := db.EnMarcha(otro, e.pool); err != nil {
		t.Fatal(err)
	}
	if err := cifrar(e, claveDePrueba); !errors.Is(err, db.ErrRequiereCorte) {
		t.Fatalf("con otro atendiendo: %v", err)
	}
	intactas(t, e, ids)
	parar()
	for limite := time.Now().Add(10 * time.Second); cifrar(e, claveDePrueba) != nil; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(limite) {
			t.Fatal("no llegó a cifrar")
		}
	}
}

// Crear y editar no dejan la dirección en claro, y se entrega con la cifrada sin que salga por ningún lado.
func TestLaDireccionSoloSeGuardaCifrada(t *testing.T) {
	e := setup(t)
	var paths []string
	dest := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		_, _ = w.Write([]byte("en " + r.URL.Path))
	}))
	t.Cleanup(dest.Close)
	first, second := dest.URL+"/primera-direccion-secreta", dest.URL+"/segunda-direccion-secreta"
	sc := webhooks.Scope{OrgID: e.org.ID, ProjectID: &e.p.ID}
	h, _, err := e.s.Create(e.ctx, sc, nil, webhooks.Input{Name: "w", URL: first, Events: []string{"*"}})
	if err != nil {
		t.Fatal(err)
	}
	if url, sealed := stored(t, e, h.ID); url != "" || opened(t, claveDePrueba, h.ID, sealed) != first || h.URL != dest.URL+"/…" {
		t.Fatalf("al crear: %q %q", url, h.URL)
	}
	// Editar sin dirección, o con la tapada, conserva la que había.
	for _, in := range []string{"", h.URL} {
		if _, err := e.s.Update(e.ctx, h.ID, webhooks.Input{Name: "w2", URL: in, Events: []string{"*"}}); err != nil {
			t.Fatal(err)
		}
		if url, sealed := stored(t, e, h.ID); url != "" || opened(t, claveDePrueba, h.ID, sealed) != first {
			t.Fatalf("al editar con %q: %q", in, url)
		}
	}
	if _, err := e.s.Update(e.ctx, h.ID, webhooks.Input{Name: "w2", URL: second, Events: []string{"*"}}); err != nil {
		t.Fatal(err)
	}
	if url, sealed := stored(t, e, h.ID); url != "" || opened(t, claveDePrueba, h.ID, sealed) != second {
		t.Fatalf("al cambiarla: %q", url)
	}
	d, err := e.s.SendPing(e.ctx, h.ID, e.org, &e.p, "ana")
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) != 1 || paths[0] != "/segunda-direccion-secreta" {
		t.Fatalf("entrega: %v", paths)
	}
	d, err = e.s.GetDelivery(e.ctx, d.ID)
	if err != nil {
		t.Fatal(err)
	}
	if all := string(d.Payload) + d.ResponseExcerpt + d.Error; strings.Contains(all, "direccion-secreta") {
		t.Fatalf("sale en la entrega: %s", all)
	}

	// Con otra clave (restauración sin la original) la dirección ni se enseña ni se da por buena al editar.
	ajeno := webhooks.New(e.q, webhooks.Config{MasterKey: otraClave, BaseURL: "https://hub.example.com", AllowPrivate: true})
	ajeno.Inline = true
	got, err := ajeno.Get(e.ctx, h.ID)
	if err != nil || got.URL != "" {
		t.Fatalf("con otra clave: %q %v", got.URL, err)
	}
	if _, err := ajeno.Update(e.ctx, h.ID, webhooks.Input{Name: "w3", Events: []string{"*"}}); err == nil {
		t.Fatal("editar sin poder leer la dirección tiene que pedirla")
	}
	if url, sealed := stored(t, e, h.ID); url != "" || opened(t, claveDePrueba, h.ID, sealed) != second {
		t.Fatal("la edición fallida cambió la dirección")
	}
}

func TestRotarLaClaveAlcanzaALaDireccion(t *testing.T) {
	e := setup(t)
	const addr = "http://127.0.0.1:1/ruta-secreta"
	h, _, err := e.s.Create(e.ctx, webhooks.Scope{OrgID: e.org.ID}, nil, webhooks.Input{Name: "w", URL: addr, Events: []string{"*"}})
	if err != nil {
		t.Fatal(err)
	}
	tx, err := e.pool.Begin(e.ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(e.ctx) }()
	if _, err := rotarsecreto.Rotar(e.ctx, tx, claveDePrueba, otraClave); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(e.ctx); err != nil {
		t.Fatal(err)
	}
	if _, sealed := stored(t, e, h.ID); opened(t, otraClave, h.ID, sealed) != addr {
		t.Fatal("la rotación no cambió la dirección cifrada")
	}
}
