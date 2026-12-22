// Package totp implementa contraseñas de un solo uso basadas en el tiempo (RFC 6238, sobre HOTP de RFC 4226) con la
// biblioteca estándar: HMAC-SHA1, 6 dígitos y pasos de 30 segundos, que es lo que entienden todas las apps de
// autenticación. No guarda nada: quien llama decide dónde vive el secreto y el último paso aceptado.
package totp

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1" //nolint:gosec // RFC 6238: es el algoritmo que usan por defecto todas las apps de autenticación
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"fmt"
	"net/url"
	"strings"
	"time"
)

const (
	// Digits es la longitud del código.
	Digits = 6
	// Period es lo que dura un paso, en segundos.
	Period = 30
	// SecretBytes es el tamaño del secreto (160 bits, el de RFC 4226).
	SecretBytes = 20
	// Window es cuántos pasos antes y después del actual se aceptan (absorbe el reloj descuadrado del teléfono).
	Window = 1
)

var b32 = base32.StdEncoding.WithPadding(base32.NoPadding)

// NewSecret devuelve un secreto aleatorio nuevo.
func NewSecret() ([]byte, error) {
	b := make([]byte, SecretBytes)
	if _, err := rand.Read(b); err != nil {
		return nil, err
	}
	return b, nil
}

// EncodeSecret es el secreto en base32 sin relleno, como lo piden las apps al escribirlo a mano.
func EncodeSecret(secret []byte) string { return b32.EncodeToString(secret) }

// DecodeSecret lee un secreto en base32 (con o sin espacios, guiones o relleno, en cualquier caja).
func DecodeSecret(s string) ([]byte, error) {
	s = strings.ToUpper(strings.NewReplacer(" ", "", "-", "", "=", "").Replace(s))
	return b32.DecodeString(s)
}

// Step es el contador de tiempo (T en RFC 6238) del instante t.
func Step(t time.Time) int64 { return t.Unix() / Period }

// Code calcula el código de un contador (HOTP, RFC 4226 §5.3).
func Code(secret []byte, counter int64) string {
	mac := hmac.New(sha1.New, secret)
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], uint64(counter))
	mac.Write(msg[:])
	sum := mac.Sum(nil)
	off := sum[len(sum)-1] & 0x0f
	bin := binary.BigEndian.Uint32(sum[off:off+4]) & 0x7fffffff
	return fmt.Sprintf("%0*d", Digits, bin%pow10(Digits))
}

func pow10(n int) uint32 {
	r := uint32(1)
	for i := 0; i < n; i++ {
		r *= 10
	}
	return r
}

// Normalize quita espacios y guiones de lo que escribió la persona; devuelve "" si no son exactamente Digits dígitos.
func Normalize(code string) string {
	code = strings.NewReplacer(" ", "", "-", "").Replace(code)
	if len(code) != Digits {
		return ""
	}
	for _, r := range code {
		if r < '0' || r > '9' {
			return ""
		}
	}
	return code
}

// Verify comprueba el código contra el instante now con una ventana de ±Window pasos. Devuelve el paso que coincidió
// (para que quien llama rechace reutilizarlo) y si hubo coincidencia. Compara en tiempo constante y recorre siempre
// toda la ventana, así que el tiempo no revela cuál paso acertó.
func Verify(secret []byte, code string, now time.Time) (step int64, ok bool) {
	code = Normalize(code)
	if code == "" {
		return 0, false
	}
	cur := Step(now)
	for d := int64(-Window); d <= Window; d++ {
		if subtle.ConstantTimeCompare([]byte(Code(secret, cur+d)), []byte(code)) == 1 {
			step, ok = cur+d, true
		}
	}
	return step, ok
}

// URI arma el `otpauth://` que leen las apps de autenticación (formato Key URI de Google Authenticator).
func URI(issuer, account string, secret []byte) string {
	label := url.PathEscape(issuer) + ":" + url.PathEscape(account)
	q := url.Values{}
	q.Set("secret", EncodeSecret(secret))
	q.Set("issuer", issuer)
	q.Set("algorithm", "SHA1")
	q.Set("digits", fmt.Sprint(Digits))
	q.Set("period", fmt.Sprint(Period))
	return "otpauth://totp/" + label + "?" + q.Encode()
}
