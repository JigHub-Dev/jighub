package live

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"jighub/internal/authz"
	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/jigdauth"
	"jighub/internal/jigdtest"
	"jighub/internal/store"
	"jighub/internal/tokens"
)

// cable es un TCP entre jighub y jigd que se puede cortar y volver a poner.
type cable struct {
	ln    net.Listener
	mu    sync.Mutex
	cut   bool
	conns []net.Conn
	no    int // conexiones rechazadas mientras estaba cortado
}

func nuevoCable(t *testing.T, to string) *cable {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	c := &cable{ln: ln}
	t.Cleanup(func() { ln.Close(); c.set(true) })
	go func() {
		for {
			in, err := ln.Accept()
			if err != nil {
				return
			}
			out, err := net.Dial("tcp", to)
			c.mu.Lock()
			if err != nil || c.cut {
				if c.cut {
					c.no++
				}
				in.Close()
				if err == nil {
					out.Close()
				}
				c.mu.Unlock()
				continue
			}
			c.conns = append(c.conns, in, out)
			c.mu.Unlock()
			go func() { _, _ = io.Copy(out, in); out.Close() }()
			go func() { _, _ = io.Copy(in, out); in.Close() }()
		}
	}()
	return c
}

func (c *cable) set(cut bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.cut = cut
	if cut {
		for _, x := range c.conns {
			x.Close()
		}
		c.conns = nil
	}
}

func (c *cable) rechazadas() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.no
}

// El flujo único contra un jigd real: dos proyectos a la vez, corte, y vuelta con lo que pasó mientras (incluido un proyecto
// creado, uno borrado y vuelto a crear y un nombre en duda), sin que un bucle que no atiende frene a los demás.
func TestRealFlujoUnicoTrasUnCorte(t *testing.T) {
	jigdtest.Binary(t)
	ctx := context.Background()
	q := store.New(dbtest.Pool(t))
	master := make([]byte, 32)
	_, _ = rand.Read(master)
	keys, err := tokens.NewKeyring(ctx, q, master)
	if err != nil {
		t.Fatal(err)
	}
	jwks := filepath.Join(t.TempDir(), "jwks.json")
	jb, _ := json.Marshal(keys.JWKS(ctx))
	if err := os.WriteFile(jwks, jb, 0o600); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	public := "http://" + addr
	jd := jigdtest.Start(t, jigdtest.Config(fmt.Sprintf(`[net]
listen_http = %q
public_url = %q

[auth.issuers.jighub]
iss = "https://jighub.flujo.test"
audience = %q
jwks = %q
algs = ["Ed25519"]
dpop = "required"
typ = ["at+jwt"]
max_lifetime_s = 300
require_client_id = true
`, addr, public, public, "file://"+jwks)))
	aguarda(t, "jigd no escucha por la red", func() bool {
		c, err := net.Dial("tcp", addr)
		if err == nil {
			c.Close()
		}
		return err == nil
	})
	for _, p := range []string{"a", "b", "callado", "lento", "testigo"} {
		jd.Create(p, map[string]string{"README.md": p + "\n"})
	}

	issuer := &jigdauth.Issuer{Iss: "https://jighub.flujo.test", Aud: public, Accounts: q, Authz: authz.New(q)}
	issuer.SetKeys(keys)
	wire := nuevoCable(t, addr)
	c, err := jigd.NewNet(jigd.NetConfig{URL: "http://" + wire.ln.Addr().String(), PublicURL: public, Auth: issuer})
	if err != nil {
		t.Fatal(err)
	}
	probe, opened := context.WithTimeout(ctx, 10*time.Second)
	defer opened()
	if _, err := c.StreamAll(probe, "", opened, func(jigd.Event) error { return nil }); errors.Is(err, jigd.ErrNoAllStream) {
		t.Skipf("%v: hace falta subir scripts/jig/JIG_VERSION", err)
	}
	w := &Watcher{JD: c, StreamBackoff: 20 * time.Millisecond}
	loops := map[string]bucle{}
	for _, p := range []string{"a", "b", "nuevo", "callado", "lento", "testigo"} {
		loops[p] = apunta(w, p)
	}
	fctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { defer close(done); w.followAll(fctx) }()
	defer func() { cancel(); <-done }()

	// recibe espera a que a esos proyectos les pidan leer el tronco (lo que hacen un land, un `reset` y la primera conexión).
	// `lento` nunca atiende.
	recibe := func(caso string, names ...string) {
		t.Helper()
		missing := map[string]bool{}
		for _, n := range names {
			missing[n] = true
		}
		aguarda(t, caso+": faltan avisos", func() bool {
			for n := range missing {
				if loops[n].pedido(w).reads&readVerify != 0 {
					delete(missing, n)
				}
			}
			return len(missing) == 0
		})
	}
	// quieto comprueba que esos no despertaron.
	quieto := func(caso string, names ...string) {
		t.Helper()
		for _, n := range names {
			if k, f := loops[n].despertado(w); k || f {
				t.Errorf("%s: despertó %s (%v %v)", caso, n, k, f)
			}
		}
	}

	// llegado entra un cambio en `testigo` y espera su aviso: jigd manda los eventos de todos los proyectos en el orden en que
	// ocurrieron, así que lo anterior a él ya se repartió.
	llegado := func(caso string) {
		t.Helper()
		jd.Land("testigo", "", caso, map[string]string{"t.txt": caso + "\n"})
		recibe(caso+" (testigo)", "testigo")
	}

	// cortar corta el cable y, ya sin flujo, descarta lo que quedara pendiente de antes.
	antes := 0 // conexiones rechazadas antes del último corte
	cortar := func() {
		t.Helper()
		antes = wire.rechazadas()
		wire.set(true)
		aguarda(t, "no notó el corte", func() bool { return !w.streaming.Load() })
		for _, n := range []string{"a", "b", "nuevo", "callado", "testigo"} {
			loops[n].despertado(w)
		}
	}

	recibe("al conectar", "a", "b", "nuevo", "callado", "testigo")
	jd.Land("lento", "", "en vivo", map[string]string{"x.txt": "1\n"})
	jd.Land("a", "", "en vivo", map[string]string{"x.txt": "1\n"})
	jd.Land("b", "", "en vivo", map[string]string{"x.txt": "1\n"})
	recibe("en vivo, dos proyectos", "a", "b")
	llegado("en vivo")
	quieto("en vivo", "nuevo", "callado")

	cortar()
	jd.Land("a", "", "durante el corte", map[string]string{"y.txt": "1\n"})
	jd.Create("nuevo", map[string]string{"README.md": "nuevo\n"})
	jd.Land("nuevo", "", "durante el corte", map[string]string{"y.txt": "1\n"})
	jd.Call("project_delete", map[string]any{"project": "b", "confirm": "b"})
	jd.Create("b", map[string]string{"README.md": "otra vez\n"})
	// El segundo intento rechazado dice que el fallo del primero ya se trató.
	aguarda(t, "cortado no reintentó", func() bool { return wire.rechazadas() >= antes+2 })
	quieto("cortado", "a", "b", "nuevo", "callado")
	wire.set(false)
	recibe("al volver", "a", "b", "nuevo")
	llegado("al volver")
	quieto("al volver se retoma, no se relee todo", "callado")

	// En duda mientras estaba cortado: qué pasó no llega, pero sí que algo pasó, y se relee; lo de los demás, entero.
	cortar()
	jd.Land("a", "", "en duda", map[string]string{"z.txt": "1\n"})
	jd.Land("b", "", "en duda", map[string]string{"z.txt": "1\n"})
	c.SetHeld([]string{"a"})
	wire.set(false)
	recibe("con un nombre en duda", "a", "b")
	llegado("en duda")
	quieto("en duda", "callado")

	if k, full := loops["lento"].despertado(w); !k || !full {
		t.Errorf("el que no atendía se queda con un aviso pendiente y los demás siguieron: %v %v", k, full)
	}
}
