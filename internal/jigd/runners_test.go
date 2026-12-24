package jigd

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// Revocar un runner por red pide `all:runners`, que solo sirve para eso: nunca `all:admin`.
func TestRunnerRevokePorRedPideAllRunners(t *testing.T) {
	want, person, err := scopeFor("runner_revoke", "")
	if err != nil || person || want != "all:runners" {
		t.Fatalf("runner_revoke = %q %v %v", want, person, err)
	}
}

type sinEmisor struct{}

func (sinEmisor) Token(context.Context, TokenRequest) (string, time.Time, error) {
	return "", time.Time{}, errors.New("la pregunta por un runner no usa el emisor")
}

func TestRunnerDenied(t *testing.T) {
	var status int
	var body, sent, auth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		sent, auth = r.URL.Path+" "+string(b), r.Header.Get("Authorization")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	defer srv.Close()
	c, err := NewNet(NetConfig{URL: srv.URL, Auth: sinEmisor{}})
	if err != nil {
		t.Fatal(err)
	}
	sign := func(_ context.Context, jkt string) (string, error) {
		if jkt == "" {
			t.Error("sin clave a la que ligar el token")
		}
		return "token-del-runner", nil
	}
	ask := func(s int, b string) (bool, error) {
		status, body = s, b
		return c.RunnerDenied(context.Background(), "runner:mini", "https://jighub", sign)
	}

	if denied, err := ask(403, `{"id":"1","ok":false,"error":{"code":"Forbidden","message":"revocado","details":{"reason":"runner_revoked"}}}`); err != nil || !denied {
		t.Fatalf("revocado: %v %v", denied, err)
	}
	if auth != "DPoP token-del-runner" {
		t.Errorf("Authorization = %q", auth)
	}
	if want := "/v1/runner_heartbeat "; len(sent) < len(want) || sent[:len(want)] != want {
		t.Errorf("petición: %q", sent)
	}
	if denied, err := ask(200, `{"id":"1","ok":true,"result":{"cancel":true,"lease_s":60}}`); err != nil || denied {
		t.Fatalf("admitido: %v %v", denied, err)
	}
	// Cualquier otra respuesta es «no se sabe».
	if denied, err := ask(403, `{"id":"1","ok":false,"error":{"code":"Forbidden","message":"sin alcance","details":{"reason":"scope"}}}`); err == nil || denied {
		t.Fatalf("otro rechazo: %v %v", denied, err)
	}
	if denied, err := ask(502, "puerta caída"); !errors.Is(err, ErrUnavailable) || denied {
		t.Fatalf("sin jigd detrás: %v %v", denied, err)
	}
	srv.Close()
	if denied, err := ask(200, ""); !errors.Is(err, ErrUnavailable) || denied {
		t.Fatalf("jigd apagado: %v %v", denied, err)
	}
}

// Por el socket local se pregunta con `runner_revoked`, y solo a un jigd que la anuncia.
func TestRunnerDeniedPorElSocket(t *testing.T) {
	caps := []string{CapRunnerRevoked}
	var revoked bool
	var fail, pingFail *Error
	var asked []map[string]any
	c := fakeJigd(t, func(op string, args map[string]any) (any, *Error) {
		switch op {
		case "ping":
			return map[string]any{"capabilities": caps}, pingFail
		case "runner_revoked":
			asked = append(asked, args)
			return map[string]any{"revoked": revoked}, fail
		}
		t.Errorf("op inesperada %s", op)
		return nil, nil
	})
	ask := func(issuer string) (bool, error) {
		return c.RunnerDenied(context.Background(), "runner:mini", issuer, func(context.Context, string) (string, error) {
			t.Error("por el socket no se firma ningún token")
			return "", nil
		})
	}

	if denied, err := ask("https://jighub"); err != nil || denied {
		t.Fatalf("admitido: %v %v", denied, err)
	}
	revoked = true
	if denied, err := ask(""); err != nil || !denied {
		t.Fatalf("revocado: %v %v", denied, err)
	}
	if len(asked) != 2 || asked[0]["id"] != "runner:mini" || asked[0]["issuer"] != "https://jighub" {
		t.Fatalf("argumentos: %v", asked)
	}
	if _, ok := asked[1]["issuer"]; ok {
		t.Fatalf("sin emisor no se manda: %v", asked[1])
	}
	// La anuncia y falla, o ni se sabe si la tiene: no se sabe nada del runner.
	fail = &Error{Code: "Internal", Message: "no se pudo leer"}
	if denied, err := ask("https://jighub"); !errors.Is(err, ErrUnavailable) || denied {
		t.Fatalf("la operación falla: %v %v", denied, err)
	}
	pingFail = &Error{Code: "Internal", Message: "no se pudo leer"}
	if denied, err := ask("https://jighub"); !errors.Is(err, ErrUnavailable) || denied {
		t.Fatalf("ping falla: %v %v", denied, err)
	}
	// Un jigd anterior: no hay a quién preguntar.
	pingFail, caps = nil, nil
	before := len(asked)
	if denied, err := ask("https://jighub"); !errors.Is(err, ErrCannotAsk) || denied || len(asked) != before {
		t.Fatalf("jigd anterior: %v %v", denied, err)
	}
	if _, err := New("/no/existe").RunnerDenied(context.Background(), "runner:mini", "", nil); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("jigd apagado: %v", err)
	}
}
