package auth_test

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/fxamacker/cbor/v2"
	"github.com/go-webauthn/webauthn/protocol"

	"jighub/internal/accounts"
	"jighub/internal/auth"
	"jighub/internal/dbtest"
	"jighub/internal/store"
)

const base = "http://localhost:8080"

var b64 = base64.RawURLEncoding

// authenticator es una passkey de software: ES256, sin attestation, con credencial descubrible.
type authenticator struct {
	key     *ecdsa.PrivateKey
	credID  []byte
	counter uint32
}

func newAuthenticator(t *testing.T) *authenticator {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	id := make([]byte, 16)
	_, _ = rand.Read(id)
	return &authenticator{key: k, credID: id}
}

func rpHash() []byte {
	h := sha256.Sum256([]byte("localhost"))
	return h[:]
}

func clientData(typ, challenge string) []byte {
	b, _ := json.Marshal(map[string]any{"type": typ, "challenge": challenge, "origin": base, "crossOrigin": false})
	return b
}

func (a *authenticator) create(t *testing.T, challenge string) *http.Request {
	t.Helper()
	cose, err := cbor.Marshal(map[int]any{
		1: 2, 3: -7, -1: 1,
		-2: a.key.PublicKey.X.FillBytes(make([]byte, 32)),
		-3: a.key.PublicKey.Y.FillBytes(make([]byte, 32)),
	})
	if err != nil {
		t.Fatal(err)
	}
	var ad bytes.Buffer
	ad.Write(rpHash())
	ad.WriteByte(0x01 | 0x04 | 0x40) // UP, UV, AT
	ad.Write([]byte{0, 0, 0, 0})
	ad.Write(make([]byte, 16)) // aaguid
	_ = binary.Write(&ad, binary.BigEndian, uint16(len(a.credID)))
	ad.Write(a.credID)
	ad.Write(cose)
	att, _ := cbor.Marshal(map[string]any{"fmt": "none", "attStmt": map[string]any{}, "authData": ad.Bytes()})
	body, _ := json.Marshal(map[string]any{
		"id": b64.EncodeToString(a.credID), "rawId": b64.EncodeToString(a.credID), "type": "public-key",
		"response": map[string]any{
			"clientDataJSON":    b64.EncodeToString(clientData("webauthn.create", challenge)),
			"attestationObject": b64.EncodeToString(att),
		},
		"clientExtensionResults": map[string]any{},
	})
	return jsonReq(body)
}

func (a *authenticator) get(t *testing.T, challenge string, userHandle []byte, tamper bool) *http.Request {
	return a.assert(t, challenge, userHandle, tamper, 0x01|0x04)
}

// getNoUV es una firma con presencia pero sin verificación de usuario.
func (a *authenticator) getNoUV(t *testing.T, challenge string, userHandle []byte) *http.Request {
	return a.assert(t, challenge, userHandle, false, 0x01)
}

func (a *authenticator) assert(t *testing.T, challenge string, userHandle []byte, tamper bool, flags byte) *http.Request {
	t.Helper()
	a.counter++
	var ad bytes.Buffer
	ad.Write(rpHash())
	ad.WriteByte(flags)
	_ = binary.Write(&ad, binary.BigEndian, a.counter)
	cd := clientData("webauthn.get", challenge)
	cdh := sha256.Sum256(cd)
	digest := sha256.Sum256(append(append([]byte{}, ad.Bytes()...), cdh[:]...))
	sig, err := ecdsa.SignASN1(rand.Reader, a.key, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	if tamper {
		sig[len(sig)-1] ^= 0xff
	}
	body, _ := json.Marshal(map[string]any{
		"id": b64.EncodeToString(a.credID), "rawId": b64.EncodeToString(a.credID), "type": "public-key",
		"response": map[string]any{
			"clientDataJSON":    b64.EncodeToString(cd),
			"authenticatorData": b64.EncodeToString(ad.Bytes()),
			"signature":         b64.EncodeToString(sig),
			"userHandle":        b64.EncodeToString(userHandle),
		},
		"clientExtensionResults": map[string]any{},
	})
	return jsonReq(body)
}

// userHandleOf es el identificador de usuario que el servidor pide guardar en la passkey (publicKey.user.id).
func userHandleOf(t *testing.T, c *protocol.CredentialCreation) []byte {
	t.Helper()
	switch id := c.Response.User.ID.(type) {
	case []byte:
		return id
	case protocol.URLEncodedBase64:
		return []byte(id)
	default:
		t.Fatalf("identificador de usuario de tipo inesperado %T", id)
		return nil
	}
}

func jsonReq(body []byte) *http.Request {
	r := httptest.NewRequest(http.MethodPost, base+"/x", bytes.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	return r
}

func newService(t *testing.T) *auth.Service {
	t.Helper()
	pool := dbtest.Pool(t)
	s, err := auth.New(pool, store.New(pool), base, false)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestOwnerRegistersThenLogsInWithPasskey(t *testing.T) {
	s := newService(t)
	ctx := context.Background()
	dev := newAuthenticator(t)

	open, _ := s.SetupOpen(ctx)
	if !open {
		t.Fatal("el registro debería estar abierto en una instalación vacía")
	}
	cer, creation, err := s.BeginRegistration(ctx, "Carmen", "Carmen")
	if err != nil {
		t.Fatal(err)
	}
	if creation.Response.AuthenticatorSelection.ResidentKey != "required" {
		t.Errorf("la passkey debe ser descubrible, ResidentKey=%q", creation.Response.AuthenticatorSelection.ResidentKey)
	}
	user, token, err := s.FinishRegistration(ctx, cer, dev.create(t, creation.Response.Challenge.String()), auth.Client{UserAgent: "prueba"})
	if err != nil {
		t.Fatalf("registro: %v", err)
	}
	if user.Handle != "carmen" || token == "" {
		t.Fatalf("usuario o token inesperado: %+v %q", user, token)
	}
	// El identificador de usuario que la passkey guardó al crearse (el que el navegador devuelve al entrar) es el de la cuenta.
	userHandle := userHandleOf(t, creation)
	if !bytes.Equal(userHandle, user.ID[:]) {
		t.Fatalf("la passkey se creó con el identificador %x y la cuenta tiene %x: la entrada sin usuario no la encontraría", userHandle, user.ID[:])
	}
	if got, err := s.UserFor(ctx, token); err != nil || got.ID != user.ID {
		t.Fatalf("la sesión del registro no vale: %v", err)
	}
	if open, _ := s.SetupOpen(ctx); open {
		t.Fatal("el registro debe cerrarse tras crear al dueño")
	}
	if _, _, err := s.BeginRegistration(ctx, "otro", "Otro"); err != auth.ErrSetupClosed {
		t.Fatalf("esperaba ErrSetupClosed, obtuve %v", err)
	}

	// Entrada con passkey descubrible.
	cer, assertion, err := s.BeginLogin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	u, token2, err := s.FinishLogin(ctx, cer, dev.get(t, assertion.Response.Challenge.String(), userHandle, false), auth.Client{UserAgent: "prueba"})
	if err != nil {
		t.Fatalf("entrada: %v", err)
	}
	if u.ID != user.ID || token2 == "" || token2 == token {
		t.Fatalf("entrada inesperada: %+v", u)
	}

	// Firma alterada: se rechaza.
	cer, assertion, _ = s.BeginLogin(ctx)
	if _, _, err := s.FinishLogin(ctx, cer, dev.get(t, assertion.Response.Challenge.String(), userHandle, true), auth.Client{UserAgent: "prueba"}); err == nil {
		t.Fatal("una firma alterada no debe entrar")
	}

	// La ceremonia se gasta: no se puede repetir.
	if _, _, err := s.FinishLogin(ctx, cer, dev.get(t, assertion.Response.Challenge.String(), userHandle, false), auth.Client{UserAgent: "prueba"}); err == nil {
		t.Fatal("una ceremonia usada no debe volver a valer")
	}

	// Cerrar sesión invalida el token.
	if err := s.EndSession(ctx, token2); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UserFor(ctx, token2); err == nil {
		t.Fatal("la sesión cerrada no debe valer")
	}
}

func TestRecoveryLinkWorksOnce(t *testing.T) {
	s := newService(t)
	ctx := context.Background()
	dev := newAuthenticator(t)
	cer, creation, _ := s.BeginRegistration(ctx, "ana", "Ana")
	user, _, err := s.FinishRegistration(ctx, cer, dev.create(t, creation.Response.Challenge.String()), auth.Client{UserAgent: "t"})
	if err != nil {
		t.Fatal(err)
	}
	link, err := s.RecoveryLink(ctx, base)
	if err != nil || !strings.HasPrefix(link, base+"/recuperar?t=") {
		t.Fatalf("enlace inesperado: %q %v", link, err)
	}
	tok := strings.TrimPrefix(link, base+"/recuperar?t=")
	u, session, _, err := s.UseRecovery(ctx, tok, auth.Client{UserAgent: "t", IP: "203.0.113.5"})
	if err != nil || u.ID != user.ID || session == "" {
		t.Fatalf("recuperación: %v", err)
	}
	if _, _, _, err := s.UseRecovery(ctx, tok, auth.Client{UserAgent: "t", IP: "203.0.113.5"}); err == nil {
		t.Fatal("el enlace de recuperación solo vale una vez")
	}
}

func TestCreateOwnerClosesSetup(t *testing.T) {
	s := newService(t)
	ctx := context.Background()
	u, err := s.CreateOwner(ctx, "Ana", "", ownerOrg)
	if err != nil {
		t.Fatal(err)
	}
	if !u.IsInstanceAdmin || u.Handle != "ana" || u.DisplayName != "ana" {
		t.Fatalf("dueño mal creado: %+v", u)
	}
	if open, err := s.SetupOpen(ctx); err != nil || open {
		t.Fatalf("el registro del dueño siguió abierto: %v %v", open, err)
	}
	if _, err := s.CreateOwner(ctx, "otra", "", ownerOrg); err != auth.ErrSetupClosed {
		t.Fatalf("esperaba ErrSetupClosed, obtuve %v", err)
	}
	link, err := s.RecoveryLink(ctx, "https://jighub.example")
	if err != nil || !strings.HasPrefix(link, "https://jighub.example/recuperar?t=") {
		t.Fatalf("enlace: %q %v", link, err)
	}
}

func TestHandleIsValidated(t *testing.T) {
	s := newService(t)
	for _, h := range []string{"", "a", "-ab", "Con Espacio", "x/y"} {
		if _, _, err := s.BeginRegistration(context.Background(), h, "x"); err == nil {
			t.Errorf("el usuario %q no debería aceptarse", h)
		}
	}
}

// El primer dueño tampoco puede quedarse con un nombre que es una ruta de la plataforma, ni por el navegador ni por la terminal.
func TestFirstOwnerCannotTakeAReservedName(t *testing.T) {
	s := newService(t)
	ctx := context.Background()
	for _, h := range []string{"admin", "API", "registro", "jighub", "well-known", "migrar", "owner", "soporte", "r00t", "adm1n"} {
		if _, _, err := s.BeginRegistration(ctx, h, "x"); accounts.HandleReason(err) != accounts.HandleReserved {
			t.Errorf("registro con %q: %v", h, err)
		}
		if _, err := s.CreateOwner(ctx, h, "", ownerOrg); accounts.HandleReason(err) != accounts.HandleReserved {
			t.Errorf("crear-dueno con %q: %v", h, err)
		}
	}
	if open, err := s.SetupOpen(ctx); err != nil || !open {
		t.Fatalf("un nombre rechazado no debe cerrar el registro: %v %v", open, err)
	}
	if _, err := s.CreateOwner(ctx, "ana", "", ownerOrg); err != nil {
		t.Fatal(err)
	}
}
