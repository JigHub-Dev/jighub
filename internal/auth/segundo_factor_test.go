package auth_test

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"jighub/internal/auth"
	"jighub/internal/store"
	"jighub/internal/totp"
	"jighub/internal/twofactor"
)

// withTOTP entra a Ana con GitHub, le activa el TOTP y devuelve el servicio y su secreto.
func withTOTP(t *testing.T, a *acct) (twofactor.Enrollment, *twofactor.Service, store.User) {
	t.Helper()
	ctx := context.Background()
	first, err := a.s.LoginWithProfile(ctx, gh("1", "ana"), auth.OAuthData{}, a.opts(auth.SignupInvite))
	if err != nil || first.Token == "" || first.Pending.String() != "00000000-0000-0000-0000-000000000000" {
		t.Fatalf("sin TOTP entra directo: %+v %v", first, err)
	}
	tf := twofactor.New(a.pool, bytes.Repeat([]byte{3}, 32))
	enr, err := tf.Begin(ctx, first.User)
	if err != nil {
		t.Fatal(err)
	}
	sec, _ := totp.DecodeSecret(enr.Secret)
	if _, err := tf.Confirm(ctx, first.User, totp.Code(sec, totp.Step(timeNow())), "ip"); err != nil {
		t.Fatal(err)
	}
	return enr, tf, first.User
}

func TestEntradaSocialConTOTPPideSegundoFactor(t *testing.T) {
	a := newAcct(t)
	ctx := context.Background()
	_, tf, ana := withTOTP(t, a)

	out, err := a.s.LoginWithProfile(ctx, gh("1", "ana"), auth.OAuthData{}, a.opts(auth.SignupInvite))
	if err != nil {
		t.Fatal(err)
	}
	if out.Token != "" || out.Pending.String() == "00000000-0000-0000-0000-000000000000" || out.User.ID != ana.ID {
		t.Fatalf("con TOTP no se abre sesión, se deja un reto: %+v", out)
	}
	// El reto no es una sesión: su id no autentica a nadie.
	if _, err := a.s.UserFor(ctx, out.Pending.String()); err == nil {
		t.Fatal("el id del reto no debe valer como sesión")
	}
	ch, err := a.s.SecondFactorChallenge(ctx, out.Pending)
	if err != nil || ch.User.ID != ana.ID || ch.Via != "github" {
		t.Fatalf("reto: %+v %v", ch, err)
	}
	// Código malo: el reto sigue y no hay sesión. Código bueno (de recuperación): se gasta el reto y se abre sesión.
	if _, err := tf.Verify(ctx, ana, "000000", "ip"); !errors.Is(err, twofactor.ErrInvalidCode) {
		t.Fatalf("código malo: %v", err)
	}
	rows, _ := a.q.ListAuditForActor(ctx, store.ListAuditForActorParams{ActorID: &ana.ID, ID: 1 << 62, Limit: 50})
	var asked bool
	for _, r := range rows {
		asked = asked || r.Action == "auth.2fa.required"
	}
	if !asked {
		t.Fatal("falta auth.2fa.required en la auditoría")
	}
	user, token, err := a.s.FinishSecondFactor(ctx, out.Pending, auth.Client{UserAgent: "navegador"})
	if err != nil || token == "" || user.ID != ana.ID {
		t.Fatalf("terminar: %v", err)
	}
	if u, err := a.s.UserFor(ctx, token); err != nil || u.ID != ana.ID {
		t.Fatalf("la sesión vale: %v", err)
	}
	if _, _, err := a.s.FinishSecondFactor(ctx, out.Pending, auth.Client{UserAgent: "navegador"}); !errors.Is(err, auth.ErrNoChallenge) {
		t.Fatalf("el reto se gasta: %v", err)
	}
	// Un reto de otro tiempo o inventado no sirve.
	if _, err := a.s.SecondFactorChallenge(ctx, ana.ID); !errors.Is(err, auth.ErrNoChallenge) {
		t.Fatalf("reto inventado: %v", err)
	}
	// Una cuenta nueva (sin TOTP) no pasa por aquí.
	if out, err := a.s.LoginWithProfile(ctx, gh("9", "beto"), auth.OAuthData{}, a.opts(auth.SignupOpen)); err != nil || out.Token == "" {
		t.Fatalf("cuenta nueva: %+v %v", out, err)
	}
}

func TestEnlaceDeRecuperacionConTOTP(t *testing.T) {
	a := newAcct(t)
	ctx := context.Background()
	_, _, ana := withTOTP(t, a)

	link, err := a.s.RecoveryLink(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	u, session, pending, err := a.s.UseRecovery(ctx, strings.TrimPrefix(link, base+"/recuperar?t="), auth.Client{UserAgent: "t", IP: "203.0.113.5"})
	if err != nil || u.ID != ana.ID || session != "" || pending.String() == "00000000-0000-0000-0000-000000000000" {
		t.Fatalf("el enlace de recuperación también pide el segundo factor: %q %v %v", session, pending, err)
	}
	ch, err := a.s.SecondFactorChallenge(ctx, pending)
	if err != nil || ch.Via != "recuperacion" {
		t.Fatalf("reto: %+v %v", ch, err)
	}
	a.s.CancelSecondFactor(ctx, pending)
	if _, err := a.s.SecondFactorChallenge(ctx, pending); err == nil {
		t.Fatal("cancelado")
	}
}

func TestPasskeyConVerificacionNoPideSegundoFactor(t *testing.T) {
	a := newAcct(t)
	ctx := context.Background()
	_, tf, _ := withTOTP(t, a)
	_ = tf

	// Ana vincula una passkey y entra solo con ella aunque tenga TOTP: la passkey ya es dos factores (UV obligatorio).
	var ana store.User
	ana, _ = a.q.GetUserByHandle(ctx, "ana")
	dev := newAuthenticator(t)
	cer, creation, err := a.s.BeginAddPasskey(ctx, ana.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.s.FinishAddPasskey(ctx, cer, ana.ID, "llave", "ip", dev.create(t, creation.Response.Challenge.String())); err != nil {
		t.Fatal(err)
	}
	cer, assertion, err := a.s.BeginLogin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if assertion.Response.UserVerification != "required" {
		t.Fatalf("la entrada con passkey exige verificación de usuario: %q", assertion.Response.UserVerification)
	}
	u, token, err := a.s.FinishLogin(ctx, cer, dev.get(t, assertion.Response.Challenge.String(), ana.ID[:], false), auth.Client{UserAgent: "prueba"})
	if err != nil || token == "" || u.ID != ana.ID {
		t.Fatalf("la passkey entra sin segundo factor: %v", err)
	}
	// Una passkey sin verificación de usuario (solo presencia) se rechaza.
	cer, assertion, _ = a.s.BeginLogin(ctx)
	if _, _, err := a.s.FinishLogin(ctx, cer, dev.getNoUV(t, assertion.Response.Challenge.String(), ana.ID[:]), auth.Client{UserAgent: "prueba"}); err == nil {
		t.Fatal("una passkey sin verificación de usuario no debe entrar")
	}
}

func TestNoSeQuitaLaUltimaPasskeyBajoLaPolitica(t *testing.T) {
	a := newAcct(t)
	ctx := context.Background()
	first, err := a.s.LoginWithProfile(ctx, gh("1", "ana"), auth.OAuthData{}, a.opts(auth.SignupInvite))
	if err != nil {
		t.Fatal(err)
	}
	ana := first.User
	dev := newAuthenticator(t)
	cer, creation, _ := a.s.BeginAddPasskey(ctx, ana.ID)
	if err := a.s.FinishAddPasskey(ctx, cer, ana.ID, "llave", "ip", dev.create(t, creation.Response.Challenge.String())); err != nil {
		t.Fatal(err)
	}
	if err := a.q.SetOrgStrongAuth(ctx, store.SetOrgStrongAuthParams{ID: a.org.ID, RequireStrongAuth: true}); err != nil {
		t.Fatal(err)
	}
	creds, _ := a.q.ListCredentials(ctx, ana.ID)
	if err := a.s.RemovePasskey(ctx, ana.ID, creds[0].CredentialID, "ip"); !errors.Is(err, auth.ErrLastStrongFactor) {
		t.Fatalf("la organización exige un factor y es el único: %v", err)
	}
	// Con la política apagada sí (queda GitHub).
	if err := a.q.SetOrgStrongAuth(ctx, store.SetOrgStrongAuthParams{ID: a.org.ID, RequireStrongAuth: false}); err != nil {
		t.Fatal(err)
	}
	if err := a.s.RemovePasskey(ctx, ana.ID, creds[0].CredentialID, "ip"); err != nil {
		t.Fatal(err)
	}
}

func timeNow() time.Time { return time.Now() }
