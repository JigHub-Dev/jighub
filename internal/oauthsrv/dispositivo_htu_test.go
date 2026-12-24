package oauthsrv

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"jighub/internal/tokens"
)

// Quien entra por una dirección que no es la de la instalación tiene que saber cuál es.
func TestProofForAnotherAddressNamesTheInstallation(t *testing.T) {
	const issuer = "https://hub.example.com"
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	b64 := base64.RawURLEncoding
	head, _ := json.Marshal(map[string]any{"typ": "dpop+jwt", "alg": "Ed25519",
		"jwk": map[string]string{"kty": "OKP", "crv": "Ed25519", "x": b64.EncodeToString(pub)}})
	body, _ := json.Marshal(map[string]any{"jti": "uno", "htm": http.MethodPost, "htu": "http://alias.example.com/oauth/device_authorization", "iat": time.Now().Unix()})
	signed := b64.EncodeToString(head) + "." + b64.EncodeToString(body)
	r := httptest.NewRequest(http.MethodPost, "/oauth/device_authorization", nil)
	r.Header.Set("DPoP", signed+"."+b64.EncodeToString(ed25519.Sign(priv, []byte(signed))))

	s := &Service{Issuer: issuer, Devices: tokens.NewExchanger(nil, nil, nil, nil, issuer, nil)}
	_, _, e := s.proof(r, s.Devices.DeviceAuthorizationURL())
	if e == nil || e.Code != "invalid_dpop_proof" || !strings.Contains(e.Desc, issuer) {
		t.Fatalf("debe nombrar la dirección de la instalación: %+v", e)
	}
}
