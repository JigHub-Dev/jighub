package push

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"time"
)

// vapidLife es lo que vale la firma de un envío (RFC 8292 §2 pide menos de 24 h).
const vapidLife = 12 * time.Hour

var b64 = base64.RawURLEncoding

// Key es la clave VAPID de la instalación: con ella se firma cada envío y su parte pública es la que el navegador ata a la
// suscripción.
type Key struct {
	priv   *ecdsa.PrivateKey
	public []byte // punto sin comprimir, 65 bytes
}

// NewKey deriva la clave VAPID de la clave de la instalación: la misma en todos los procesos y tras reiniciar.
func NewKey(master []byte) (*Key, error) {
	raw, err := Derive(master)
	if err != nil {
		return nil, err
	}
	return parseKey(raw)
}

// Derive da la parte privada en crudo, la que internal/llaves guarda para que cambiar la maestra no la cambie.
func Derive(master []byte) ([]byte, error) {
	for i := range byte(8) { // un valor fuera del orden de la curva es rarísimo: se pasa al siguiente
		m := hmac.New(sha256.New, master)
		m.Write([]byte("jighub:vapid:v1"))
		m.Write([]byte{i})
		raw := m.Sum(nil)
		if _, err := ecdsa.ParseRawPrivateKey(elliptic.P256(), raw); err == nil {
			return raw, nil
		}
	}
	return nil, errors.New("push: no se pudo derivar la clave VAPID") // idioma: no
}

func parseKey(raw []byte) (*Key, error) {
	priv, err := ecdsa.ParseRawPrivateKey(elliptic.P256(), raw)
	if err != nil {
		return nil, errors.New("push: la clave VAPID guardada no vale") // idioma: no
	}
	public, err := priv.PublicKey.Bytes()
	if err != nil {
		return nil, err
	}
	return &Key{priv: priv, public: public}, nil
}

// Public es la clave pública en base64url, lo que pide PushManager.subscribe.
func (k *Key) Public() string { return b64.EncodeToString(k.public) }

// authorization es la cabecera «vapid t=…, k=…» (RFC 8292): un JWT ES256 para el origen del servicio de avisos.
func (k *Key) authorization(audience, subject string, now time.Time) (string, error) {
	claims, err := json.Marshal(map[string]any{"aud": audience, "exp": now.Add(vapidLife).Unix(), "sub": subject})
	if err != nil {
		return "", err
	}
	signed := b64.EncodeToString([]byte(`{"typ":"JWT","alg":"ES256"}`)) + "." + b64.EncodeToString(claims)
	digest := sha256.Sum256([]byte(signed))
	r, s, err := ecdsa.Sign(rand.Reader, k.priv, digest[:])
	if err != nil {
		return "", err
	}
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	s.FillBytes(sig[32:])
	return "vapid t=" + signed + "." + b64.EncodeToString(sig) + ", k=" + k.Public(), nil
}
