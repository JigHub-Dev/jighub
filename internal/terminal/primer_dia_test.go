package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// El primer día de un agente: «jh quien» dice de quién responde, que es a quien se le pide lo que falte.
func TestQuienDiceQuienRespondePorElAgente(t *testing.T) {
	for who, want := range map[string]string{
		`{"kind":"user","handle":"ana"}`: "Responde por ti: @ana.",
		`{"kind":"org","handle":"acme"}`: "Responde por ti: la organización acme.",
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = io.WriteString(w, `{"handle":"bot","kind":"agent","responsible":`+who+`}`)
		}))
		code, out, errs := correr(conSesion(t, srv.URL), "quien")
		srv.Close()
		if code != 0 || !strings.Contains(out, want) {
			t.Errorf("%d %q %q", code, out, errs)
		}
	}
}

// Con el agente en pausa no se le manda a entrar otra vez: su token sigue siendo bueno.
func TestAgentePausadoNoPideTokenNuevo(t *testing.T) {
	f := errorAPI(&respuesta{estado: http.StatusUnauthorized, datos: []byte(`{"error":{"code":"agent_paused","message":"Este agente está en pausa."}}`), cab: http.Header{}})
	if f.salida != salidaSesion || strings.Contains(f.msg, "Vuelve a entrar") || !strings.Contains(f.msg, "en pausa") {
		t.Errorf("salida=%d %q", f.salida, f.msg)
	}
}

// Un token de agente sin user.read entra igual: es bueno, y se dice qué no se puede saber con él.
func TestEntrarSinLeerElPerfil(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(w, `{"error":{"code":"forbidden","message":"A tu token le falta el permiso «leer tu perfil» (user.read)."}}`)
	}))
	defer srv.Close()
	code, out, errs := correrCon(t.TempDir()+"/cfg", tokenAgente, false, "entrar", srv.URL, "--con-token")
	if code != 0 || !strings.Contains(out, "El token no lleva user.read") || !strings.Contains(out, "cola siguiente") {
		t.Errorf("%d %q %q", code, out, errs)
	}
}

// Sin nada en ninguna cola se dice que solo se reparte de los proyectos propios: sin rol en ninguno la respuesta es igual.
func TestColaSiguienteVaciaDiceDeDondeSeReparte(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"taken":false}`)
	}))
	defer srv.Close()
	code, out, errs := correr(conSesion(t, srv.URL), "cola", "siguiente")
	if code != 0 || !strings.Contains(out, "donde eres miembro") || !strings.Contains(out, "jh quien") {
		t.Errorf("%d %q %q", code, out, errs)
	}
}

// Sin user.read, «retomar» dice qué casilla marcar en el token nuevo y con qué orden entrar con él.
func TestRetomarSinPerfilDiceQueMarcar(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(w, `{"error":{"code":"forbidden","message":"A tu token le falta el permiso «Ver el perfil propio» (user.read)."}}`)
	}))
	t.Cleanup(srv.Close)
	dir := t.TempDir() + "/cfg"
	if code, _, errs := correrCon(dir, tokenAgente, false, "entrar", srv.URL, "--con-token"); code != 0 {
		t.Fatalf("entrar: %d %s", code, errs)
	}
	code, _, errs := correrCon(dir, "", false, "retomar")
	if code == 0 || !strings.Contains(errs, "marcar «Ver el perfil propio»") || !strings.Contains(errs, "entrar "+srv.URL+" --con-token <") {
		t.Fatalf("retomar: %d\n%s", code, errs)
	}
}
