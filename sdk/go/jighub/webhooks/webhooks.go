// Package webhooks firma y verifica las entregas de webhooks de jighub. Es la misma cuenta que hace el servidor
// (internal/webhooks/deliver.go): `Jighub-Signature: t=<segundos>,v1=<hex>` con v1 = HMAC-SHA256(secreto, "<t>.<cuerpo>").
// La marca de tiempo va dentro de lo firmado: quien recibe rechaza las entregas viejas (repetición).
package webhooks

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Cabeceras de cada entrega.
const (
	HeaderEvent     = "Jighub-Event"
	HeaderDelivery  = "Jighub-Delivery"
	HeaderEventID   = "Jighub-Event-Id"
	HeaderSignature = "Jighub-Signature"
)

// DefaultTolerance es lo más viejo que se acepta por costumbre.
const DefaultTolerance = 5 * time.Minute

// Errores de Verify.
var (
	ErrMalformed = errors.New("firma mal formada")
	ErrTimestamp = errors.New("la marca de tiempo está fuera de la tolerancia")
	ErrMismatch  = errors.New("la firma no coincide")
)

// Sign firma un cuerpo. Sirve para probar tu receptor.
func Sign(secret string, at time.Time, body []byte) string {
	t := strconv.FormatInt(at.Unix(), 10)
	m := hmac.New(sha256.New, []byte(secret))
	m.Write([]byte(t))
	m.Write([]byte("."))
	m.Write(body)
	return "t=" + t + ",v1=" + hex.EncodeToString(m.Sum(nil))
}

// Verify comprueba la cabecera de firma de una entrega recibida con el cuerpo tal cual llegó (sin volver a codificarlo).
// `tolerance` es lo más viejo que se acepta (DefaultTolerance es lo habitual); 0 no comprueba la hora. Cabecera con varias
// firmas v1 (durante una rotación de secreto): vale si alguna coincide.
func Verify(secret, header string, body []byte, now time.Time, tolerance time.Duration) error {
	var ts string
	var sigs []string
	for _, part := range strings.Split(header, ",") {
		k, v, ok := strings.Cut(strings.TrimSpace(part), "=")
		if !ok {
			continue
		}
		switch k {
		case "t":
			ts = v
		case "v1":
			sigs = append(sigs, v)
		}
	}
	sec, err := strconv.ParseInt(ts, 10, 64)
	if err != nil || len(sigs) == 0 {
		return ErrMalformed
	}
	at := time.Unix(sec, 0)
	if tolerance > 0 {
		if d := now.Sub(at); d > tolerance || d < -tolerance {
			return ErrTimestamp
		}
	}
	_, want, _ := strings.Cut(Sign(secret, at, body), ",v1=")
	for _, s := range sigs {
		if hmac.Equal([]byte(s), []byte(want)) {
			return nil
		}
	}
	return ErrMismatch
}

// maxBody es lo más grande que lee VerifyRequest.
const maxBody = 1 << 20

// VerifyRequest lee el cuerpo de una petición entrante (hasta 1 MiB), comprueba su firma con la hora actual y lo devuelve.
func VerifyRequest(secret string, r *http.Request, tolerance time.Duration) ([]byte, error) {
	body, err := io.ReadAll(io.LimitReader(r.Body, maxBody+1))
	if err != nil {
		return nil, err
	}
	if len(body) > maxBody {
		return nil, errors.New("el cuerpo es demasiado grande")
	}
	if err := Verify(secret, r.Header.Get(HeaderSignature), body, time.Now(), tolerance); err != nil {
		return nil, err
	}
	return body, nil
}
