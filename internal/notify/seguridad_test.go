package notify_test

import (
	"strings"
	"testing"

	"context"
	"jighub/internal/audit"
	"jighub/internal/idioma"
	"jighub/internal/notify"
	"jighub/internal/store"
)

func TestSecurityTextSaysWhatAndWhereToFixIt(t *testing.T) {
	for _, a := range []string{audit.LoginNewDevice, audit.RecoveryCodeUsed, audit.PasskeyAdded, audit.PasskeyRemoved, audit.TOTPEnabled,
		audit.TOTPDisabled, audit.TOTPLocked, audit.IdentityLinked, audit.IdentityUnlinked, audit.SSOLinked, audit.LoginRecovery, audit.TokenCreated, audit.TokenRotated,
		audit.OAuthGrantCreated, audit.AccountEmailChangeRequested, audit.AccountEmailChanged} {
		title, body, href := notify.SecurityText(idioma.Con(context.Background(), "es"), a, "github", "203.0.113.7", map[string]any{"nombre": "ci", "titular": "ana"})
		if title == "" || !strings.HasPrefix(href, "/ajustes/") || !strings.Contains(body, "203.0.113.7") || !strings.Contains(body, "Si no fuiste tú") {
			t.Errorf("%s: %q / %q / %q", a, title, body, href)
		}
	}
	if _, body, _ := notify.SecurityText(idioma.Con(context.Background(), "es"), audit.LoginEmailRecovery, "", "203.0.113.7", nil); !strings.Contains(body, "revisa tus tokens y aplicaciones") {
		t.Errorf("recuperar por correo no manda revisar tokens: %q", body)
	}
	if title, _, _ := notify.SecurityText(idioma.Con(context.Background(), "es"), audit.TokenRevoked, "x", "", nil); title != "" {
		t.Error("revocar un token no avisa")
	}
}

func TestSecurityNoticesComeFromTheAuditOnceAndReachTheAccountAddress(t *testing.T) {
	ctx, q, _, _, users := setup(t)
	ana, email := users[1], "ana@ejemplo.test"
	if err := q.SetUserEmail(ctx, store.SetUserEmailParams{ID: ana.ID, Email: &email}); err != nil {
		t.Fatal(err)
	}
	for _, e := range []audit.Event{
		{ActorID: ana.ID, Action: audit.PasskeyAdded, ResourceKind: "passkey", ResourceID: "portátil"},
		{Action: audit.TOTPDisabled, ResourceKind: "user", ResourceID: ana.Handle}, // desde la línea de comandos: sin actor
		{ActorID: ana.ID, Action: audit.TokenRevoked, ResourceKind: "token"},
	} {
		if err := audit.Write(ctx, q, e); err != nil {
			t.Fatal(err)
		}
	}
	hub := notify.New(q, notify.OrgDirectory{Q: q}, nil)
	for i, want := range []int{2, 0} {
		n, err := hub.PublishSecurity(ctx)
		if err != nil || n != want {
			t.Fatalf("pasada %d: %d avisos (%v), quería %d", i, n, err, want)
		}
	}
	var to, sent []string
	m := &notify.Mailer{Q: q, Cfg: notify.MailConfig{Addr: "x:25", From: "jighub <j@ejemplo.test>", BaseURL: "https://hub.test"}, Transport: func(addr, _, body, _, _ string) error {
		to, sent = append(to, addr), append(sent, body)
		return nil
	}}
	if n, err := m.Flush(ctx); err != nil || n != 1 {
		t.Fatalf("correos: %d (%v)", n, err)
	}
	if to[0] != email || !strings.Contains(sent[0], "no se pueden apagar") || !strings.Contains(sent[0], "https://hub.test/ajustes/seguridad?de_aviso=1") {
		t.Fatalf("correo a %v: %s", to, sent[0])
	}
}

func TestAppRequestsReachOwnersOncePerRequest(t *testing.T) {
	ctx, q, org, _, users := setup(t)
	carmen, ana := users[0], users[1]
	app, err := q.CreateOAuthApp(ctx, store.CreateOAuthAppParams{ClientID: "jh_app_prueba", Name: "Tablero externo", OwnerUserID: &ana.ID,
		RedirectUris: []string{"https://app.ejemplo.test/vuelta"}, Scopes: []string{"perfil"}, CreatedBy: &ana.ID})
	if err != nil {
		t.Fatal(err)
	}
	ask := func() int64 {
		t.Helper()
		n, err := q.CreateOAuthOrgRequest(ctx, store.CreateOAuthOrgRequestParams{OrgID: org.ID, AppID: app.ID, UserID: ana.ID})
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	hub := notify.New(q, notify.OrgDirectory{Q: q}, nil)
	publish := func(want int) {
		t.Helper()
		n, err := hub.PublishAppRequests(ctx)
		if err != nil || n != want {
			t.Fatalf("%d avisos (%v), quería %d", n, err, want)
		}
	}
	ask()
	publish(1)
	if ask() != 0 {
		t.Fatal("reintentar no crea otra solicitud")
	}
	publish(0)
	inbox := func(u store.User) int {
		t.Helper()
		rows, err := q.ListInbox(ctx, store.ListInboxParams{UserID: u.ID, MaxFilas: 10})
		if err != nil {
			t.Fatal(err)
		}
		return len(rows)
	}
	if inbox(carmen) != 1 || inbox(ana) != 0 || inbox(users[2]) != 0 {
		t.Fatalf("avisados: dueño %d, quien pide %d, otra %d", inbox(carmen), inbox(ana), inbox(users[2]))
	}
	got, err := q.ListInbox(ctx, store.ListInboxParams{UserID: carmen.ID, MaxFilas: 10})
	if err != nil || len(got) != 1 || !strings.HasSuffix(got[0].Title, " en "+org.Slug) {
		t.Fatalf("el aviso nombra la organización por su nombre corto: %v %+v", err, got)
	}
	if err := q.CloseAppRequestNotices(ctx, notify.AppRequestSubject(org.ID, app.ID)); err != nil {
		t.Fatal(err)
	}
	if inbox(carmen) != 0 {
		t.Fatal("resuelta la solicitud, el aviso se cierra")
	}
	// Descartada y vuelta a pedir es otra solicitud.
	if _, err := q.DeleteOAuthOrgRequests(ctx, store.DeleteOAuthOrgRequestsParams{OrgID: org.ID, AppID: app.ID}); err != nil {
		t.Fatal(err)
	}
	ask()
	publish(1)
}
