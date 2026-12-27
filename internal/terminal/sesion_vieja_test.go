package terminal

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// revocador es un jighub de mentira que apunta los tokens que le piden cerrar y contesta a eso con `estado`.
type revocador struct {
	url      string
	estado   int
	mu       sync.Mutex
	cerrados []string
}

func nuevoRevocador(t *testing.T, estado int) *revocador {
	t.Helper()
	x := &revocador{estado: estado}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/user":
			_ = json.NewEncoder(w).Encode(map[string]any{"handle": "bot", "kind": "agent"})
		case "/oauth/revoke":
			x.mu.Lock()
			x.cerrados = append(x.cerrados, r.PostFormValue("token"))
			x.mu.Unlock()
			w.WriteHeader(x.estado)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	x.url = srv.URL
	return x
}

func (x *revocador) pedidos() []string {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.cerrados
}

func TestEntrarLimpiaLaSesionVieja(t *testing.T) {
	const acceso, refresco = "jh_oat_viejoAccesoViejoAcceso0123456789", "jh_ort_viejoRefrescoViejoRefresco012345"
	// entra deja el sesion.json de la 2251 apuntando a `de` y entra en `en`.
	entra := func(t *testing.T, de, en string) (ruta string, antes []byte, salida string) {
		t.Helper()
		dir := filepath.Join(t.TempDir(), "cfg")
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		ruta = filepath.Join(dir, "sesion.json")
		antes, err := json.Marshal(sesion{Servidor: de, Clase: claseDispositivo, Token: acceso, Refresco: refresco})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(ruta, antes, 0o600); err != nil {
			t.Fatal(err)
		}
		code, out, errs := correrCon(dir, tokenAgente+"\n", false, "entrar", en, "--con-token")
		if code != 0 {
			t.Fatalf("entrar: %d %s %s", code, out, errs)
		}
		for _, secreto := range []string{acceso, refresco, tokenAgente} {
			if strings.Contains(out+errs, secreto) {
				t.Error("salió un token por la pantalla")
			}
		}
		if s, err := (almacen{dir}).de(en).leerPropia(); err != nil || s.Token != tokenAgente {
			t.Errorf("no quedó la sesión nueva: %v", err)
		}
		return ruta, antes, out
	}

	t.Run("mismo jighub: la cierra y la borra", func(t *testing.T) {
		a := nuevoRevocador(t, http.StatusOK)
		ruta, _, out := entra(t, a.url, a.url)
		if got := a.pedidos(); len(got) != 1 || got[0] != refresco {
			t.Errorf("no se pidió cerrar la vieja: %d peticiones", len(got))
		}
		if _, err := os.Lstat(ruta); !os.IsNotExist(err) {
			t.Errorf("el archivo sigue ahí: %v", err)
		}
		if !strings.Contains(out, "Se cerró en "+a.url) || !strings.Contains(out, ruta) {
			t.Errorf("no lo dijo: %s", out)
		}
	})

	t.Run("no se puede cerrar: no la borra y avisa", func(t *testing.T) {
		a := nuevoRevocador(t, http.StatusInternalServerError)
		ruta, antes, out := entra(t, a.url, a.url)
		if queda, err := os.ReadFile(ruta); err != nil || string(queda) != string(antes) {
			t.Errorf("el archivo no quedó como estaba: %v", err)
		}
		if !strings.Contains(out, "no se pudo cerrar") || !strings.Contains(out, "Ajustes → Máquinas y claves → Máquinas") {
			t.Errorf("no avisó: %s", out)
		}
	})

	t.Run("de otro jighub: no se toca", func(t *testing.T) {
		a, b := nuevoRevocador(t, http.StatusOK), nuevoRevocador(t, http.StatusOK)
		ruta, antes, out := entra(t, a.url, b.url)
		if queda, err := os.ReadFile(ruta); err != nil || string(queda) != string(antes) {
			t.Errorf("el archivo no quedó como estaba: %v", err)
		}
		if len(a.pedidos())+len(b.pedidos()) != 0 {
			t.Error("se pidió cerrar la sesión de otro jighub")
		}
		if strings.Contains(out, ruta) {
			t.Errorf("habló del archivo de otro: %s", out)
		}
	})
}
