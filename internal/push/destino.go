package push

import (
	"crypto/ecdh"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/url"
	"strings"
)

// ErrDevice es una suscripción que no se admite: otra dirección que la de un servicio de avisos conocido, o claves que no lo son.
var ErrDevice = errors.New("push: suscripción no admisible") // idioma: no

const maxEndpoint = 2048

// Subscription es lo que da el navegador para enviarle avisos.
type Subscription struct {
	Endpoint     string
	P256dh, Auth []byte
}

// ParseSubscription valida lo que manda el navegador (claves en base64url).
func ParseSubscription(endpoint, p256dh, auth string) (Subscription, error) {
	if _, err := checkEndpoint(endpoint); err != nil {
		return Subscription{}, err
	}
	public, err := b64.DecodeString(strings.TrimRight(p256dh, "="))
	if err != nil {
		return Subscription{}, ErrDevice
	}
	if _, err := ecdh.P256().NewPublicKey(public); err != nil {
		return Subscription{}, ErrDevice
	}
	secret, err := b64.DecodeString(strings.TrimRight(auth, "="))
	if err != nil || len(secret) != 16 {
		return Subscription{}, ErrDevice
	}
	return Subscription{Endpoint: endpoint, P256dh: public, Auth: secret}, nil
}

// checkEndpoint solo deja pasar https a los servicios de avisos de Google, Mozilla, Apple y Microsoft: la dirección la pone
// quien tiene la sesión, así que sin esta lista jighub haría peticiones adonde se le dijera.
func checkEndpoint(raw string) (*url.URL, error) {
	if len(raw) > maxEndpoint {
		return nil, ErrDevice
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Opaque != "" || u.User != nil || u.Fragment != "" {
		return nil, ErrDevice
	}
	host := u.Hostname()
	if u.Host != host && u.Host != host+":443" || !pushHost(host) {
		return nil, ErrDevice
	}
	return u, nil
}

func pushHost(host string) bool {
	switch host {
	case "fcm.googleapis.com", "updates.push.services.mozilla.com":
		return true
	}
	// Apple y Microsoft reparten por subdominios; el punto del sufijo impide que valga «evilpush.apple.com».
	sub, ok := strings.CutSuffix(host, ".push.apple.com")
	if !ok {
		sub, ok = strings.CutSuffix(host, ".notify.windows.com")
	}
	if !ok {
		return false
	}
	for label := range strings.SplitSeq(sub, ".") {
		if label == "" || strings.Trim(label, "abcdefghijklmnopqrstuvwxyz0123456789-") != "" {
			return false
		}
	}
	return true
}

// Fingerprint es la huella con la que la página reconoce «este dispositivo»: SHA-256 en hexadecimal de la dirección.
func Fingerprint(endpoint string) string {
	h := sha256.Sum256([]byte(endpoint))
	return hex.EncodeToString(h[:])
}
