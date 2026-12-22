package onboarding_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/onboarding"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// Espejo saliente (docs/diseno/ESPEJO-SALIENTE.md): contra un jigd real y un destino servido por git http-backend con receive-pack.

const pushToken = "s3creto"

type pushEnv struct {
	*mirrorEnv
	bare, url string
	sent      []uuid.UUID
}

func newPushEnv(t *testing.T) *pushEnv {
	t.Helper()
	m := newMirrorEnv(t)
	source := serveGit(t, m.linearRepo(), "")
	m.importProject(source.URL + "/demo.git")
	root := filepath.Join(m.root, "destino")
	bare := filepath.Join(root, "copia.git")
	if err := os.MkdirAll(bare, 0o755); err != nil {
		t.Fatal(err)
	}
	git(t, bare, nil, "init", "-q", "--bare", "-b", "main")
	git(t, bare, nil, "config", "http.receivepack", "true")
	p := &pushEnv{mirrorEnv: m, bare: bare}
	p.url = serveGit(t, root, pushToken).URL + "/copia.git"
	m.svc.PushAllowPrivate = true
	m.svc.EnqueuePushMirror = func(_ context.Context, _ pgx.Tx, id uuid.UUID) error {
		p.sent = append(p.sent, id)
		return nil
	}
	return p
}

func (p *pushEnv) request() onboarding.PushMirrorRequest {
	return onboarding.PushMirrorRequest{Project: p.project, URL: p.url, Branch: "main", Token: pushToken}
}

func (p *pushEnv) enablePush() store.ProjectPushMirror {
	p.t.Helper()
	m, err := p.svc.EnablePushMirror(p.ctx, p.caller(p.owner), p.request())
	if err != nil {
		p.t.Fatal(err)
	}
	return m
}

func (p *pushEnv) push(id uuid.UUID) {
	p.t.Helper()
	if err := p.svc.RunPushMirror(rls.WithOrg(p.ctx, p.org.ID), id, true); err != nil {
		p.t.Fatal(err)
	}
}

func (p *pushEnv) row() store.ProjectPushMirror {
	p.t.Helper()
	m, err := p.q.GetPushMirrorByProject(p.ctx, p.project.ID)
	if err != nil {
		p.t.Fatal(err)
	}
	return m
}

func (p *pushEnv) rows() (n int) {
	p.t.Helper()
	if err := p.db.QueryRow(p.ctx, "SELECT count(*) FROM project_push_mirrors").Scan(&n); err != nil {
		p.t.Fatal(err)
	}
	return n
}

// foreign confirma en el destino algo que jighub no envió y devuelve su cabeza.
func (p *pushEnv) foreign() string {
	t := p.t
	dir := filepath.Join(p.root, "ajeno")
	git(t, p.root, nil, "clone", "-q", p.bare, dir)
	if err := os.WriteFile(filepath.Join(dir, "suyo.txt"), []byte("de otra persona\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	env := p.author("2026-03-01T10:00:00Z")
	git(t, dir, env, "checkout", "-q", "-B", "main")
	git(t, dir, env, "add", "-A")
	git(t, dir, env, "commit", "-q", "-m", "confirmado en el destino")
	git(t, dir, nil, "push", "-q", "origin", "main")
	return git(t, p.bare, nil, "rev-parse", "main")
}

func forbiddenKind(err error) bool {
	var ae *accounts.Error
	return errors.As(err, &ae) && ae.Kind == accounts.KindForbidden
}

func TestPushMirrorSendsTheTrunkAndNeverForces(t *testing.T) {
	p := newPushEnv(t)
	m := p.enablePush()
	if len(p.sent) != 1 || p.sent[0] != m.ID {
		t.Fatalf("el primer envío debía quedar en la cola: %v", p.sent)
	}
	p.push(m.ID)
	got := p.row()
	if got.Status != onboarding.MirrorActive || got.Error != "" || got.LastTx != int64(len(p.records())) || !got.LastSentAt.Valid {
		t.Fatalf("tras el primer envío: %+v", got)
	}
	mirror, err := p.jd.client.GitMirror(p.ctx, p.project.JigdProject, false)
	if err != nil || mirror.HeadCommit == nil {
		t.Fatal(mirror, err)
	}
	if head := git(t, p.bare, nil, "rev-parse", "main"); head != *mirror.HeadCommit || head != got.LastHead {
		t.Fatalf("el destino quedó en %s; jig en %s", head, *mirror.HeadCommit)
	}
	theirs := p.foreign()
	if err := p.svc.RetryPushMirror(p.ctx, p.caller(p.owner), p.project, ""); err != nil {
		t.Fatal(err)
	}
	p.push(m.ID)
	got = p.row()
	if got.Status != onboarding.MirrorPaused || got.PauseReason != onboarding.PushDiverged || !strings.Contains(got.Error, "No se fuerza") {
		t.Fatalf("con historia ajena debía pararse: %+v", got)
	}
	if strings.Contains(got.Error, pushToken) {
		t.Error("el token salió en el error")
	}
	if head := git(t, p.bare, nil, "rev-parse", "main"); head != theirs {
		t.Fatalf("se pisó lo del destino: %s", head)
	}
}

func TestPushMirrorRefusesADestinationThatWasNotEmpty(t *testing.T) {
	p := newPushEnv(t)
	theirs := p.foreign()
	m := p.enablePush()
	p.push(m.ID)
	if got := p.row(); got.PauseReason != onboarding.PushDiverged || got.LastTx != 0 {
		t.Fatalf("un destino con otra historia: %+v", got)
	}
	if head := git(t, p.bare, nil, "rev-parse", "main"); head != theirs {
		t.Fatalf("se pisó lo del destino: %s", head)
	}
}

func TestPushMirrorPermissionsAndOrgRule(t *testing.T) {
	p := newPushEnv(t)
	reader := p.caller(p.reader)
	if _, err := p.svc.EnablePushMirror(p.ctx, reader, p.request()); !forbiddenKind(err) {
		t.Fatalf("un lector no configura el envío: %v", err)
	}
	// Quien mantiene ajusta el proyecto, pero no decide adónde sale su código.
	if err := accounts.New(p.svc.Pool, p.svc.Authz).SetProjectUserRole(p.ctx, p.caller(p.owner), p.project, "lector", authz.RoleMaintainer); err != nil {
		t.Fatal(err)
	}
	if _, err := p.svc.EnablePushMirror(p.ctx, reader, p.request()); !forbiddenKind(err) {
		t.Fatalf("un mantenedor no configura el envío: %v", err)
	}
	if p.rows() != 0 {
		t.Fatal("quedó un destino guardado")
	}
	m := p.enablePush()
	if err := p.svc.RetryPushMirror(p.ctx, reader, p.project, "otro-token"); !forbiddenKind(err) {
		t.Errorf("un mantenedor no cambia el token: %v", err)
	}
	if err := accounts.New(p.svc.Pool, p.svc.Authz).SetProjectUserRole(p.ctx, p.caller(p.owner), p.project, "lector", authz.RoleReader); err != nil {
		t.Fatal(err)
	}
	if err := p.svc.RetryPushMirror(p.ctx, reader, p.project, ""); !forbiddenKind(err) {
		t.Errorf("un lector no reintenta: %v", err)
	}
	if err := p.svc.PushNowMirror(p.ctx, reader, p.project); !forbiddenKind(err) {
		t.Errorf("un lector no pide envíos: %v", err)
	}
	if err := p.svc.DisablePushMirror(p.ctx, reader, p.project); !forbiddenKind(err) {
		t.Errorf("un lector no lo apaga: %v", err)
	}

	acc := accounts.New(p.svc.Pool, p.svc.Authz)
	rules := accounts.OrgRulesInput{MaxVisibility: authz.VisPublic, ForbidPushMirror: true}
	if err := acc.SetOrgRules(p.ctx, p.caller(p.owner), p.org, rules); err != nil {
		t.Fatal(err)
	}
	if got := p.row(); got.Status != onboarding.MirrorPaused || got.PauseReason != onboarding.PushRule {
		t.Fatalf("la regla debía parar lo que había: %+v", got)
	}
	if err := p.svc.RetryPushMirror(p.ctx, p.caller(p.owner), p.project, ""); !forbiddenKind(err) {
		t.Errorf("con la regla no se reanuda: %v", err)
	}
	p.push(m.ID)
	if out := git(t, p.bare, nil, "for-each-ref"); out != "" {
		t.Errorf("con la regla salió código: %s", out)
	}
	if err := p.svc.DisablePushMirror(p.ctx, p.caller(p.owner), p.project); err != nil {
		t.Fatalf("apagar vale siempre: %v", err)
	}
	if _, err := p.svc.EnablePushMirror(p.ctx, p.caller(p.owner), p.request()); !forbiddenKind(err) {
		t.Errorf("con la regla no se configura: %v", err)
	}
}

func TestPushMirrorCredentialDiesWithDisableTransferAndDelete(t *testing.T) {
	p := newPushEnv(t)
	p.enablePush()
	if got := p.row(); len(got.TokenSealed) == 0 || strings.Contains(string(got.TokenSealed), pushToken) {
		t.Fatal("el token se guarda cifrado")
	}
	if err := p.svc.DisablePushMirror(p.ctx, p.caller(p.owner), p.project); err != nil {
		t.Fatal(err)
	}
	if p.rows() != 0 {
		t.Fatal("apagar debía borrar la credencial")
	}

	p.enablePush()
	var other uuid.UUID
	if err := p.db.QueryRow(p.ctx, "INSERT INTO organizations (slug, name) VALUES ('otra', 'Otra') RETURNING id").Scan(&other); err != nil {
		t.Fatal(err)
	}
	if _, err := p.db.Exec(p.ctx, "INSERT INTO org_members (org_id, user_id, role) VALUES ($1, $2, 'owner')", other, p.owner.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := p.db.Exec(p.ctx, "SELECT jighub_traspasar_proyecto($1, $2, $3, $4)", p.project.ID, p.org.ID, other, p.owner.ID); err != nil {
		t.Fatal(err)
	}
	if p.rows() != 0 {
		t.Fatal("traspasar debía borrar la credencial")
	}

	var err error
	if p.project, err = p.q.GetProjectByID(p.ctx, p.project.ID); err != nil {
		t.Fatal(err)
	}
	p.enablePush()
	if _, err := p.db.Exec(p.ctx, "DELETE FROM projects WHERE id = $1", p.project.ID); err != nil {
		t.Fatal(err)
	}
	if p.rows() != 0 {
		t.Fatal("borrar el proyecto debía borrar la credencial")
	}
}
