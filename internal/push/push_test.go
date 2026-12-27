package push

import (
	"context"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"math/big"
	"net/http"
	"strings"
	"testing"
	"time"

	"jighub/internal/idioma"
	"jighub/internal/store"
)

func decode(t *testing.T, s string) []byte {
	t.Helper()
	b, err := b64.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// El ejemplo de la RFC 8291 (apartado 5): mismas claves y sal, mismo cuerpo byte a byte.
func TestCifradoDelVectorDeLaRFC8291(t *testing.T) {
	const (
		plain     = "When I grow up, I want to be a watermelon"
		authKey   = "BTBZMqHH6r4Tts7J_aSIgg"
		receiver  = "BCVxsr7N_eNgVRqvHtD0zTZsEc6-VV-JvLexhqUzORcxaOzi6-AYWXvTBHm4bjyPjs7Vd8pZGH6SRpkNtoIAiw4"
		senderKey = "yfWPiYE-n46HLnH0KqZOF1fJJU3MYrct3AELtAQ-oRw"
		salt      = "DGv6ra1nlYgDCS1FRnbzlw"
		want      = "DGv6ra1nlYgDCS1FRnbzlwAAEABBBP4z9KsN6nGRTbVYI_c7VJSPQTBtkgcy27mlmlMoZIIgDll6e3vCYLocInmYWAmS6TlzAC8wEqKK6PBru3jl7A" +
			"_yl95bQpu6cVPTpK4Mqgkf1CXztLVBSt2Ks3oZwbuwXPXLWyouBWLVWGNWQexSgSxsj_Qulcy4a-fN"
	)
	sender, err := ecdh.P256().NewPrivateKey(decode(t, senderKey))
	if err != nil {
		t.Fatal(err)
	}
	got, err := encryptWith([]byte(plain), decode(t, receiver), decode(t, authKey), decode(t, salt), sender)
	if err != nil {
		t.Fatal(err)
	}
	if b64.EncodeToString(got) != want {
		t.Fatalf("cuerpo = %s", b64.EncodeToString(got))
	}
}

type captured struct{ req *http.Request }

func (c *captured) RoundTrip(r *http.Request) (*http.Response, error) {
	c.req = r
	return &http.Response{StatusCode: http.StatusCreated, Body: io.NopCloser(strings.NewReader("")), Header: http.Header{}, Request: r}, nil
}

func TestEnvioFirmadoConVAPID(t *testing.T) {
	master := []byte(strings.Repeat("k", 32))
	key, err := NewKey(master)
	if err != nil {
		t.Fatal(err)
	}
	if again, _ := NewKey(master); again.Public() != key.Public() {
		t.Fatal("la clave VAPID cambia entre arranques")
	}
	ua, _ := ecdh.P256().NewPrivateKey([]byte(strings.Repeat("\x01", 32)))
	rt := &captured{}
	c := &Client{HTTP: &http.Client{Transport: rt}, key: key, subject: "https://jighub.example"}
	sub := Subscription{Endpoint: "https://fcm.googleapis.com/fcm/send/abc", P256dh: ua.PublicKey().Bytes(), Auth: make([]byte, 16)}
	if err := c.Send(context.Background(), sub, []byte("{}")); err != nil {
		t.Fatal(err)
	}
	h := rt.req.Header
	if h.Get("Content-Encoding") != "aes128gcm" || h.Get("TTL") != "86400" {
		t.Errorf("cabeceras: %v", h)
	}
	token, public, ok := strings.Cut(strings.TrimPrefix(h.Get("Authorization"), "vapid t="), ", k=")
	if !ok || public != key.Public() {
		t.Fatalf("Authorization = %q", h.Get("Authorization"))
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		t.Fatalf("JWT = %q", token)
	}
	var claims struct {
		Aud, Sub string
		Exp      int64
	}
	if err := json.Unmarshal(decode(t, parts[1]), &claims); err != nil {
		t.Fatal(err)
	}
	if claims.Aud != "https://fcm.googleapis.com" || claims.Sub != "https://jighub.example" ||
		claims.Exp <= time.Now().Unix() || claims.Exp > time.Now().Add(24*time.Hour).Unix() {
		t.Errorf("claims = %+v", claims)
	}
	pub, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), decode(t, public))
	if err != nil {
		t.Fatal(err)
	}
	sig := decode(t, parts[2])
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if len(sig) != 64 || !ecdsa.Verify(pub, digest[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) {
		t.Error("la firma no verifica")
	}
}

func TestDireccionesRechazadas(t *testing.T) {
	ua, _ := ecdh.P256().NewPrivateKey([]byte(strings.Repeat("\x01", 32)))
	p256dh, auth := b64.EncodeToString(ua.PublicKey().Bytes()), b64.EncodeToString(make([]byte, 16))
	for _, endpoint := range []string{
		"https://fcm.googleapis.com/fcm/send/a", "https://updates.push.services.mozilla.com/wpush/v2/a",
		"https://web.push.apple.com/a", "https://api.push.apple.com/a", "https://db5p.notify.windows.com/w/?token=a", "https://fcm.googleapis.com:443/a",
	} {
		if _, err := ParseSubscription(endpoint, p256dh, auth); err != nil {
			t.Errorf("%s: %v", endpoint, err)
		}
	}
	for _, endpoint := range []string{
		"", "http://fcm.googleapis.com/a", "https://127.0.0.1/a", "https://localhost/a", "https://example.com/a",
		"https://fcm.googleapis.com.example.com/a", "https://examplefcm.googleapis.com/a", "https://fcm.googleapis.com:8443/a",
		"https://user@fcm.googleapis.com/a", "https://fcm.googleapis.com@example.com/a", "https://notify.windows.com/a",
		"https://evilnotify.windows.com/a", "https://push.apple.com/a", "https://evilpush.apple.com/a",
		"https://web.push.apple.com.example.com/a", "https://a..notify.windows.com/a", "https://[::1]/a",
		"https://fcm.googleapis.com/a#b", "https://web.push.apple.com/" + strings.Repeat("a", maxEndpoint),
	} {
		if _, err := ParseSubscription(endpoint, p256dh, auth); !errors.Is(err, ErrDevice) {
			t.Errorf("%q se admitió (%v)", endpoint, err)
		}
	}
	const ok = "https://web.push.apple.com/a"
	for name, k := range map[string][2]string{
		"clave corta": {auth, auth}, "punto fuera de la curva": {b64.EncodeToString(append([]byte{4}, make([]byte, 64)...)), auth},
		"auth corto": {p256dh, "AAAA"}, "no base64": {"%%", auth},
	} {
		if _, err := ParseSubscription(ok, k[0], k[1]); !errors.Is(err, ErrDevice) {
			t.Errorf("%s se admitió (%v)", name, err)
		}
	}
}

func TestHorasDeSilencioEnLaZonaDelDispositivo(t *testing.T) {
	from, to := int16(22*60), int16(7*60)
	d := store.PushDevice{Tz: "America/Bogota", QuietFrom: &from, QuietTo: &to} // UTC-5
	for _, c := range []struct {
		utc, end string
	}{
		{"2026-12-22T04:00:00Z", "2026-12-22T12:00:00Z"}, // 23:00 en Bogotá
		{"2026-12-22T11:59:00Z", "2026-12-22T12:00:00Z"},
		{"2026-12-22T12:00:00Z", ""},
		{"2026-12-22T20:00:00Z", ""},
		{"2026-12-23T03:00:00Z", "2026-12-23T12:00:00Z"}, // 22:00, antes de medianoche
	} {
		now, _ := time.Parse(time.RFC3339, c.utc)
		end, quiet := QuietUntil(now, d)
		if quiet != (c.end != "") || quiet && end.UTC().Format(time.RFC3339) != c.end {
			t.Errorf("%s: %v %v", c.utc, end.UTC(), quiet)
		}
	}
	if _, quiet := QuietUntil(time.Now(), store.PushDevice{Tz: "UTC"}); quiet {
		t.Error("sin horas no hay silencio")
	}
}

func TestSinTextoElAvisoSoloDiceLaClase(t *testing.T) {
	items := []item{{class: classBroken, title: "SECRETO título", body: "SECRETO cuerpo", path: "/a/b", tag: "n1"}}
	two := append(items, item{class: classMention, title: "SECRETO otro", path: "/a/c", tag: "c2"})
	for _, m := range []message{compose(idioma.Con(context.Background(), "es"), items, false, false), compose(idioma.Con(context.Background(), "es"), two, false, false)} {
		if strings.Contains(m.T+m.B+m.Tag, "SECRETO") {
			t.Errorf("con el texto apagado salió %+v", m)
		}
	}
	if m := compose(idioma.Con(context.Background(), "es"), items, true, false); m.T != "SECRETO título" || m.B != "SECRETO cuerpo" || m.U != "/a/b" {
		t.Errorf("con el texto: %+v", m)
	}
	if m := compose(idioma.Con(context.Background(), "es"), two, false, false); m.U != inbox || m.T != "2 avisos nuevos" || !strings.Contains(m.B, "Te mencionaron: 1") {
		t.Errorf("resumen: %+v", m)
	}
}

func TestVariasPreguntasAbrenLaPaginaDePreguntas(t *testing.T) {
	two := []item{{class: classQuestion, path: "/a/b/preguntas#p-1"}, {class: classQuestion, path: "/a/c/preguntas#p-2"}}
	if m := compose(idioma.Con(context.Background(), "es"), two, false, false); m.U != "/" || m.B != "Un agente te pregunta: 2" {
		t.Errorf("solo preguntas: %+v", m)
	}
	if m := compose(idioma.Con(context.Background(), "es"), append(two, item{class: classLimit}), false, false); m.U != inbox {
		t.Errorf("mezcladas: %+v", m)
	}
}
