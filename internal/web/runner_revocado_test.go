package web_test

// Un runner revocado en el servidor de jig (`jig runner revoke` no pasa por jighub): pierde su token y el buzón al momento, se
// enseña como «Revocado» y la ejecución que tenía vuelve a la cola.

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/jigd"
	"jighub/internal/rls"
	"jighub/internal/runners"
	"jighub/internal/tasks"
)

// jigQueRevoca es lo que jigd contesta de un runner: admitido, revocado o nada.
type jigQueRevoca struct {
	revoked, down bool
	token         string // el de la última pregunta
	id, issuer    string // por quién fue
}

func (j *jigQueRevoca) RevokeRunner(context.Context, string, string) (jigd.RunnerRevoked, error) {
	return jigd.RunnerRevoked{Revoked: true}, nil
}

func (j *jigQueRevoca) RunnerDenied(ctx context.Context, id, issuer string, sign func(context.Context, string) (string, error)) (bool, error) {
	j.id, j.issuer = id, issuer
	tok, err := sign(ctx, "clave-de-jighub")
	if err != nil {
		return false, err
	}
	j.token = tok
	if j.down {
		return false, jigd.ErrUnavailable
	}
	return j.revoked, nil
}

// registered registra un runner del proyecto `jig` y lo deja sin recoger todavía.
func registered(t *testing.T, e *devEnv, m maquina, name string) (device string) {
	t.Helper()
	device, user := e.begin(t, m, "jig-runner")
	expect(t, e.cpost(t, "/dispositivo/aprobar", map[string][]string{"user_code": {user}, "nombre": {name}, "proyecto": {e.jig.ID.String()}}), 200, "Runner registrado")
	return device
}

func TestRunnerRevocadoEnJigPierdeElToken(t *testing.T) {
	e := newDeviceEnv(t)
	j := &jigQueRevoca{}
	e.srv.RunnersForTest().Jigd = j
	m := nuevaMaquina(t, "203.0.113.40")
	got, out := e.poll(t, m, "jig-runner", registered(t, e, m, "mini"))
	if got != 200 {
		t.Fatalf("recoger: %d %v", got, out)
	}
	sub, _ := jwtClaims(t, out)["sub"].(string)
	// El token de la pregunta es de ese runner, no abre ningún proyecto y va ligado a la clave de quien pregunta.
	c := jwtClaims(t, map[string]any{"access_token": j.token})
	cnf, _ := c["cnf"].(map[string]any)
	if c["sub"] != sub || c["scope"] != "project:jighub-sin-proyecto:run" || cnf["jkt"] != "clave-de-jighub" {
		t.Fatalf("token de la pregunta: %v", c)
	}
	// Por el socket local se pregunta sin token, por el mismo `sub` e `iss`.
	if j.id != sub || j.issuer == "" || j.issuer != c["iss"] {
		t.Fatalf("se preguntó por %q de %q: %v", j.id, j.issuer, c)
	}
	refresh := out["refresh_token"].(string)

	// jigd no contesta: no se da nada, no se le dice que está revocado y el refresco no se gasta.
	j.down = true
	got, out = e.refresh(t, m, "jig-runner", refresh)
	want(t, got, out, 503, "temporarily_unavailable")
	if n := e.cuenta(t, `SELECT count(*) FROM runners WHERE revoked_at IS NOT NULL`); n != 0 {
		t.Fatalf("sin respuesta se revocó: %d", n)
	}
	j.down = false
	got, out = e.refresh(t, m, "jig-runner", refresh)
	if got != 200 {
		t.Fatalf("con jig de vuelta: %d %v", got, out)
	}

	j.revoked = true
	got, out = e.refresh(t, m, "jig-runner", out["refresh_token"].(string))
	want(t, got, out, 400, "invalid_grant")
	if n := e.cuenta(t, `SELECT count(*) FROM runners WHERE revoked_at IS NOT NULL AND revoked_reason = $1`, runners.RevokedInJig); n != 1 {
		t.Fatalf("no quedó revocado en jighub: %d", n)
	}
	if n := e.cuenta(t, `SELECT count(*) FROM oauth_grants WHERE runner_id IS NOT NULL AND revoked_at IS NULL`); n != 0 {
		t.Fatalf("le queda sesión: %d", n)
	}
	if n := e.cuenta(t, `SELECT count(*) FROM audit_events WHERE action = 'runner.revoked' AND org_id = $1`, e.equipo.ID); n != 1 {
		t.Errorf("auditoría: %d", n)
	}
	expect(t, e.get(t, "/ajustes/maquinas"), 200, "mini", "Revocado")

	// Otro que ni siquiera ha recogido su token: se le niega.
	m2 := nuevaMaquina(t, "203.0.113.41")
	got, out = e.poll(t, m2, "jig-runner", registered(t, e, m2, "portatil"))
	want(t, got, out, 400, "invalid_grant")
}

func TestRunnerRevocadoEnJigSaleRevocadoSinPedirToken(t *testing.T) {
	e := newDeviceEnv(t)
	j := &jigQueRevoca{}
	e.srv.RunnersForTest().Jigd = j
	m := nuevaMaquina(t, "203.0.113.42")
	if got, out := e.poll(t, m, "jig-runner", registered(t, e, m, "mini")); got != 200 {
		t.Fatalf("recoger: %d %v", got, out)
	}
	j.revoked = true // `jig runner` sale al saberse revocado y no vuelve a pedir token
	expect(t, e.get(t, "/ajustes/maquinas"), 200, "mini", "Revocado")
	if n := e.cuenta(t, `SELECT count(*) FROM runners WHERE revoked_reason = $1`, runners.RevokedInJig); n != 1 {
		t.Fatalf("no quedó anotado: %d", n)
	}
}

// jobProof es la prueba DPoP de una petición al buzón, atada al token del trabajo.
func (m maquina) jobProof(method, htu, token string) string {
	hdr, _ := json.Marshal(map[string]any{"typ": "dpop+jwt", "alg": "Ed25519", "jwk": map[string]string{"kty": "OKP", "crv": "Ed25519", "x": b64url.EncodeToString(m.pub)}})
	ath := sha256.Sum256([]byte(token))
	claims, _ := json.Marshal(map[string]any{"jti": uuid.NewString(), "htm": method, "htu": htu, "iat": time.Now().Unix(), "ath": b64url.EncodeToString(ath[:])})
	signing := b64url.EncodeToString(hdr) + "." + b64url.EncodeToString(claims)
	return signing + "." + b64url.EncodeToString(ed25519.Sign(m.priv, []byte(signing)))
}

func TestRunnerRevocadoEnJigLaEjecucionVuelveALaCola(t *testing.T) {
	e := newDeviceEnv(t)
	j := &jigQueRevoca{}
	e.srv.RunnersForTest().Jigd = j
	m := nuevaMaquina(t, "203.0.113.43")
	got, out := e.poll(t, m, "jig-runner", registered(t, e, m, "mini"))
	if got != 200 {
		t.Fatalf("recoger: %d %v", got, out)
	}
	sub, _ := jwtClaims(t, out)["sub"].(string)

	var state, boxURL, boxToken string
	state = "queued"
	submits := 0
	lastJigd.mu.Lock()
	lastJigd.hook = func(op string, args map[string]any) (any, *jigd.Error, bool) {
		switch op {
		case "task_list":
			return map[string]any{"tx": 3, "tasks": []any{map[string]any{"name": "revisar", "table": map[string]any{"run": "true"}}}}, nil, true
		case "job_submit":
			submits++
			if box, ok := args["outbox"].(map[string]any); ok && submits == 1 {
				boxURL, _ = box["url"].(string)
				boxToken, _ = box["token"].(string)
			}
			return map[string]any{"job_id": fmt.Sprintf("j%d", submits)}, nil, true
		case "job_status":
			if args["job_id"] == "j1" {
				return map[string]any{"state": state, "runner": sub}, nil, true
			}
			return map[string]any{"state": "queued"}, nil, true
		}
		return nil, nil, false
	}
	lastJigd.mu.Unlock()
	setState := func(v string) { lastJigd.mu.Lock(); state = v; lastJigd.mu.Unlock() }

	ctx := rls.Maintenance(context.Background(), "prueba: ejecuciones")
	ana := mustUser(t, e.env, "ana")
	p := e.jig
	run, err := e.srv.TaskRuns().Run(ctx, tasks.Request{Project: p, Actor: authz.ActorOf(ana), Name: "ana", Task: "revisar", Tx: 3})
	if err != nil {
		t.Fatal(err)
	}
	logLine := func() *httptest.ResponseRecorder {
		t.Helper()
		url := boxURL + "/log"
		r := httptest.NewRequest(http.MethodPost, url, bytes.NewReader([]byte(`{"offset":0,"data":"aG9sYQo="}`)))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Authorization", "Bearer "+boxToken)
		r.Header.Set("DPoP", m.jobProof(http.MethodPost, url, boxToken))
		w := httptest.NewRecorder()
		e.h.ServeHTTP(w, r)
		return w
	}
	if !strings.HasPrefix(boxURL, origin) {
		t.Fatalf("buzón: %q", boxURL)
	}

	setState("claimed")
	expect(t, logLine(), 200, `"stop":false`)
	if run, err = e.srv.TaskRuns().Get(ctx, p, run.ID); err != nil || run.State != tasks.RunRunning {
		t.Fatalf("no quedó en marcha: %v %v", run.State, err)
	}

	// Revocado y jig sin contestar: la ejecución no se toca.
	setState("lost")
	j.revoked, j.down = true, true
	if _, err := e.srv.TaskRuns().Refresh(ctx, p, run, -time.Hour); err == nil {
		t.Fatal("sin respuesta de jig se dio por sabido")
	}
	if n := e.cuenta(t, `SELECT count(*) FROM task_runs WHERE state = 'running'`); n != 1 {
		t.Fatalf("la ejecución cambió sin respuesta de jig: %d", n)
	}

	// El buzón se corta en la misma petición, y con ella la ejecución vuelve a la cola.
	j.down = false
	expect(t, logLine(), 403)
	if n := e.cuenta(t, `SELECT count(*) FROM task_runs WHERE id = $1 AND state = 'canceled'`, run.ID); n != 1 {
		t.Fatalf("la que iba a medias no quedó cancelada: %d", n)
	}
	if n := e.cuenta(t, `SELECT count(*) FROM task_runs WHERE id <> $1 AND state = 'queued' AND job_id = 'j2' AND task = 'revisar' AND tx = 3`, run.ID); n != 1 {
		t.Fatalf("no volvió a la cola: %d", n)
	}
	expect(t, logLine(), 200, `"stop":true`)
	if n := e.cuenta(t, `SELECT count(*) FROM task_runs`); n != 2 {
		t.Fatalf("se repitió más de una vez: %d", n)
	}
}
