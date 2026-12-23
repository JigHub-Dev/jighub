package terminal

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type pedidoMCP struct{ metodo, consulta, autorizacion, version string }

// mcpDeMentira contesta lo justo del protocolo. «tools/call» falla como jighub y «prompts/list» quiere redirigir a `otro`.
func mcpDeMentira(t *testing.T, otro string) (*httptest.Server, func() []pedidoMCP) {
	t.Helper()
	var candado sync.Mutex
	var vistos []pedidoMCP
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var m struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &m)
		candado.Lock()
		vistos = append(vistos, pedidoMCP{m.Method, r.URL.RawQuery, r.Header.Get("Authorization"), r.Header.Get(cabeceraVersionMCP)})
		candado.Unlock()
		resultado := `{"tools":[]}`
		switch m.Method {
		case "initialize":
			resultado = `{"protocolVersion":"2025-06-18","capabilities":{"tools":{}},"serverInfo":{"name":"mentira","version":"1"}}`
		case "notifications/initialized":
			w.WriteHeader(http.StatusAccepted)
			return
		case "tools/call":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(w, `{"error":{"code":"forbidden","message":"No puedes."}}`)
			return
		case "prompts/list":
			http.Redirect(w, r, otro+"/mcp", http.StatusTemporaryRedirect)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"jsonrpc":"2.0","id":`+string(m.ID)+`,"result":`+resultado+`}`)
	}))
	t.Cleanup(srv.Close)
	return srv, func() []pedidoMCP {
		candado.Lock()
		defer candado.Unlock()
		return append([]pedidoMCP(nil), vistos...)
	}
}

const saludoMCP = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"prueba","version":"1"}}}
{"jsonrpc":"2.0","method":"notifications/initialized"}
`

// respuestasMCP exige que la salida sea solo protocolo y la reparte por id.
func respuestasMCP(t *testing.T, salida string) map[string]string {
	t.Helper()
	porID := map[string]string{}
	for _, l := range strings.Split(strings.TrimSpace(salida), "\n") {
		var m struct {
			Version string          `json:"jsonrpc"`
			ID      json.RawMessage `json:"id"`
		}
		if json.Unmarshal([]byte(l), &m) != nil || m.Version != "2.0" {
			t.Fatalf("por la salida va algo que no es del protocolo: %q", l)
		}
		porID[string(m.ID)] = l
	}
	return porID
}

func TestMCPReenviaConElTokenDeLaSesion(t *testing.T) {
	srv, vistos := mcpDeMentira(t, "")
	dir := conSesion(t, srv.URL)
	code, out, errs := correrCon(dir, saludoMCP+`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`+"\n", false,
		"mcp", "--conjuntos", "codigo,issues", "--solo-lectura")
	if code != 0 || errs != "" {
		t.Fatalf("%d %q", code, errs)
	}
	r := respuestasMCP(t, out)
	if len(r) != 2 || !strings.Contains(r["1"], `"mentira"`) || !strings.Contains(r["2"], `"tools"`) {
		t.Fatalf("respuestas: %v", r)
	}
	pedidos := vistos()
	if len(pedidos) != 3 {
		t.Fatalf("pedidos: %+v", pedidos)
	}
	for _, x := range pedidos {
		if x.autorizacion != "Bearer "+tokenAgente || x.consulta != "readonly=1&toolsets=codigo%2Cissues" {
			t.Errorf("%+v", x)
		}
	}
	if pedidos[2].version != "2025-06-18" {
		t.Errorf("sin la versión acordada: %+v", pedidos[2])
	}
	if strings.Contains(out+errs, tokenAgente) {
		t.Error("salió el token")
	}
}

func TestMCPUnFalloNoRompeLoDemasNiSeSigueUnaRedireccion(t *testing.T) {
	ajeno, vistosAjeno := mcpDeMentira(t, "")
	srv, _ := mcpDeMentira(t, ajeno.URL)
	dir := conSesion(t, srv.URL)
	code, out, errs := correrCon(dir, saludoMCP+
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"x"}}`+"\n"+
		`{"jsonrpc":"2.0","id":3,"method":"prompts/list"}`+"\n"+
		`{"jsonrpc":"2.0","id":4,"method":"tools/list"}`+"\n", false, "mcp")
	if code != 0 {
		t.Fatalf("%d %q", code, errs)
	}
	r := respuestasMCP(t, out)
	if !strings.Contains(r["2"], "No puedes. (forbidden)") || !strings.Contains(r["3"], "otra dirección") || !strings.Contains(r["4"], `"result"`) {
		t.Errorf("respuestas: %v", r)
	}
	if !strings.Contains(errs, "No puedes.") {
		t.Errorf("el aviso no salió por los errores: %q", errs)
	}
	if len(vistosAjeno()) != 0 {
		t.Error("se siguió la redirección")
	}
}

func TestMCPConLaSesionDeUnaPersonaDiceQueHacer(t *testing.T) {
	srv, vistos := mcpDeMentira(t, "")
	dir := filepath.Join(t.TempDir(), "cfg")
	s := sesion{Servidor: srv.URL, Clase: claseDispositivo, Token: "jh_oat_0123456789abcdefghijABCDEFGHIJ0123456789",
		Refresco: "jh_ort_0123456789abcdefghijABCDEFGHIJ0123456789", Vence: time.Now().Add(time.Hour)}
	if err := (almacen{dir}).de(srv.URL).guardar(s); err != nil {
		t.Fatal(err)
	}
	code, out, errs := correrCon(dir, saludoMCP, false, "mcp")
	if code != salidaSesion || out != "" || !strings.Contains(errs, "--con-token") || !strings.Contains(errs, "claude mcp add jighub") {
		t.Errorf("%d %q %q", code, out, errs)
	}
	if len(vistos()) != 0 {
		t.Error("no tenía que pedir nada")
	}
}
