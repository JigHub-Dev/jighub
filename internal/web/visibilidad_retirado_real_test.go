package web_test

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/purgados"
	"jighub/internal/store"
	"jighub/internal/tokens"
)

// outsider es un ajeno: sin cuenta, por la red y sin token; y con cuenta pero sin nada en el proyecto. `jig clone` pide entrar
// siempre, así que lo que se comprueba es que se descargue o no lo que bajaría un clon.
type outsider struct {
	e   *redEnv
	web *http.Client
	n   int
}

func newOutsider(t *testing.T, e *redEnv) *outsider {
	t.Helper()
	pem, err := os.ReadFile(e.cert)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM(pem)
	return &outsider{e: e, web: &http.Client{Timeout: 30 * time.Second,
		Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}}}}
}

// anonymous pide op sin token y dice si jigd entregó el resultado.
func (o *outsider) anonymous(t *testing.T, op, args string) bool {
	t.Helper()
	res, err := o.web.Post(o.e.public+"/v1/"+op, "application/json", strings.NewReader(`{"id":"a1","op":"`+op+`","args":`+args+`}`))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	return res.StatusCode == http.StatusOK && bytes.Contains(raw, []byte(`"ok":true`))
}

// stranger dice si el canje de `jig login` le da a una cuenta recién creada la lectura de ese proyecto en jig.
func (o *outsider) stranger(t *testing.T, project string) bool {
	t.Helper()
	ctx := context.Background()
	o.n++
	handle := "ajena" + strconv.Itoa(o.n)
	u, err := o.e.q.CreateUser(ctx, store.CreateUserParams{Handle: handle, DisplayName: handle})
	if err != nil {
		t.Fatal(err)
	}
	az := authz.New(o.e.q)
	tok := tokens.New(o.e.pool(t), az)
	raw, _, err := tok.Create(ctx, accounts.Caller{Actor: authz.ActorOf(u), IP: "203.0.113.1"},
		tokens.CreateInput{Owner: u, Name: "leer", Permissions: []authz.Action{authz.ProjectRead}})
	if err != nil {
		t.Fatal(err)
	}
	ex := tokens.NewExchanger(tok, o.e.srv.Keyring(), az, o.e.q, "http://localhost:8080", []string{o.e.public})
	want := "project:" + project + ":read"
	res, refused := ex.Exchange(ctx, tokens.ExchangeRequest{GrantType: tokens.GrantTokenExchange, SubjectToken: raw, Audience: o.e.public,
		Scope: want, IP: "198.51.100.8"})
	return refused == nil && slices.Contains(strings.Fields(res.Scope), want)
}

func (o *outsider) expect(t *testing.T, when, project string, open bool) {
	t.Helper()
	for op, args := range map[string]string{
		"log":  `{"project":"` + project + `"}`,
		"tree": `{"project":"` + project + `"}`,
		"cat":  `{"project":"` + project + `","path":"README.md"}`,
	} {
		if got := o.anonymous(t, op, args); got != open {
			t.Fatalf("%s: sin cuenta, %s de %s = %v, se esperaba %v", when, op, project, got, open)
		}
	}
	// Sin un rol en él, su cuenta no le da alcance ni cuando es público: lee como quien no tiene cuenta.
	if o.stranger(t, project) {
		t.Fatalf("%s: un ajeno con cuenta recibe token para leer %s", when, project)
	}
}

type downSink struct{ accounts.VisibilitySink }

func (downSink) SetPublic(context.Context, string, string, bool) error {
	return errors.New("jigd caído")
}

// Contra un jigd real: lo que jighub retira deja de leerlo un ajeno (y de poder bajarlo), y al devolverlo vuelve.
func TestRealRetiradoNoLoLeeUnAjeno(t *testing.T) {
	e := newRedEnv(t)
	o := newOutsider(t, e)
	ctx := context.Background()
	system := authz.AsSystem(ctx)
	acc := e.srv.Accounts()
	// closes es la pasada que reintenta en segundos (retryCloses).
	closes := func() {
		t.Helper()
		if left, err := acc.RetryPendingCloses(system); err != nil || left != 0 {
			t.Fatalf("quedan %d cierres: %v", left, err)
		}
	}
	e.srv.SyncVisibility(ctx)
	o.expect(t, "público", "mio", true)

	var project, question uuid.UUID
	if err := e.pool(t).QueryRow(ctx, `SELECT id FROM projects WHERE slug = 'mio'`).Scan(&project); err != nil {
		t.Fatal(err)
	}
	if err := e.pool(t).QueryRow(ctx, `INSERT INTO agent_questions (project_id, agent, owner, question, expires_at)
		VALUES ($1, 'a', $2, '¿?', now() + interval '1 day') RETURNING id`, project, e.ana.ID).Scan(&question); err != nil {
		t.Fatal(err)
	}

	// Cuarentena, con jigd caído: queda apuntado y se cierra al volver.
	listed(t, e.dir, purgados.NewRow(purgados.Question, project, question))
	if err := e.srv.ReapplyPurged(ctx); err != nil {
		t.Fatal(err)
	}
	sink := acc.Sink
	acc.Sink = downSink{sink}
	if left, err := acc.RetryPendingCloses(system); err == nil || left == 0 {
		t.Fatalf("con jigd caído no queda nada apuntado: %d %v", left, err)
	}
	acc.Sink = sink
	closes()
	o.expect(t, "en cuarentena", "mio", false)
	o.expect(t, "en cuarentena, lo demás", "ajeno", true)

	// Si jig quedó abierto por otra vía, la sincronización periódica lo vuelve a cerrar.
	e.jd.Call("project_access", map[string]any{"project": "mio", "public": true})
	e.srv.SyncVisibility(ctx)
	o.expect(t, "en cuarentena tras sincronizar", "mio", false)

	listed(t, e.dir)
	if err := e.srv.ReapplyPurged(ctx); err != nil {
		t.Fatal(err)
	}
	closes()
	o.expect(t, "fuera de la cuarentena", "mio", true)

	// Moderación: se oculta y se deshace.
	root := mustUser(t, e.env, "beto")
	e.sql(t, `UPDATE users SET is_instance_admin = true WHERE id = $1`, root.ID)
	root.IsInstanceAdmin = true
	admin := accounts.Caller{Actor: authz.ActorOf(root)}
	// Como en una petición: el contexto lleva a quien actúa, que es con quien se pide el token hacia jig.
	req := authz.WithActor(ctx, func() authz.Actor { return admin.Actor })
	row, err := e.q.GetProjectByID(ctx, project)
	if err != nil {
		t.Fatal(err)
	}
	if err := acc.HideProject(req, admin, row, "abuso"); err != nil {
		t.Fatal(err)
	}
	closes()
	o.expect(t, "retirado por moderación", "mio", false)
	actions, err := acc.ModerationActions(ctx, admin)
	if err != nil || len(actions) != 1 {
		t.Fatalf("acciones: %+v %v", actions, err)
	}
	if err := acc.UndoModeration(req, admin, actions[0].ID); err != nil {
		t.Fatal(err)
	}
	o.expect(t, "moderación deshecha", "mio", true)

	// Suspender a la única dueña de la organización, y levantarlo.
	e.sql(t, `INSERT INTO org_members (org_id, user_id, role) SELECT org_id, $1, 'owner' FROM projects WHERE id = $2`, e.ana.ID, project)
	if _, err := acc.Suspend(req, admin, "ana", "abuso"); err != nil {
		t.Fatal(err)
	}
	closes()
	o.expect(t, "organización suspendida", "mio", false)
	if _, err := acc.Unsuspend(req, admin, "ana"); err != nil {
		t.Fatal(err)
	}
	o.expect(t, "suspensión levantada", "mio", true)
}
