package sso

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base32"
	"errors"
	"fmt"
	"net"
	"regexp"
	"strings"
)

// Verificación de dominios: quien administra la organización publica un registro TXT en `_jighub-challenge.<dominio>`
// con el valor `jighub-verification=<token>`. Solo el dueño del DNS puede hacerlo, así que solo él puede reclamar el
// dominio y, con él, que sus correos entren por el SSO de la organización.

const (
	// ChallengeLabel es el nombre bajo el que se publica el reto.
	ChallengeLabel = "_jighub-challenge"
	// ValuePrefix antecede al token en el valor del registro TXT.
	ValuePrefix = "jighub-verification="
)

// Resolver es lo único que se pide al DNS. *net.Resolver lo cumple; las pruebas inyectan uno falso.
type Resolver interface {
	LookupTXT(ctx context.Context, name string) ([]string, error)
}

// SystemResolver consulta el DNS del sistema.
func SystemResolver() Resolver { return net.DefaultResolver }

var domainRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)+$`)

// NormalizeDomain deja un dominio en minúsculas y sin «@» ni punto final, y comprueba que lo sea.
func NormalizeDomain(s string) (string, error) {
	d := strings.ToLower(strings.TrimSpace(s))
	d = strings.TrimPrefix(d, "@")
	d = strings.TrimSuffix(d, ".")
	if len(d) > 253 || !domainRe.MatchString(d) {
		return "", errors.New("escribe un dominio como empresa.com (sin http:// ni rutas)")
	}
	if ip := net.ParseIP(d); ip != nil {
		return "", errors.New("un dominio no puede ser una dirección IP")
	}
	return d, nil
}

// DomainOf saca el dominio de un correo («ana@Empresa.com» da «empresa.com»). Un texto sin «@» se toma como el dominio.
func DomainOf(emailOrDomain string) (string, error) {
	s := strings.TrimSpace(emailOrDomain)
	if i := strings.LastIndexByte(s, '@'); i >= 0 {
		s = s[i+1:]
	}
	return NormalizeDomain(s)
}

// NewToken genera el valor secreto del reto de un dominio.
func NewToken() string {
	b := make([]byte, 20)
	if _, err := rand.Read(b); err != nil {
		panic("sin aleatoriedad del sistema: " + err.Error())
	}
	return strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(b))
}

// ChallengeHost es el nombre donde se publica el reto de un dominio.
func ChallengeHost(domain string) string { return ChallengeLabel + "." + domain }

// ChallengeValue es el valor del registro TXT.
func ChallengeValue(token string) string { return ValuePrefix + token }

// CheckDomain consulta el TXT del reto y dice si publica el token. Un dominio sin el registro no es un error: devuelve false.
func CheckDomain(ctx context.Context, r Resolver, domain, token string) (bool, error) {
	records, err := r.LookupTXT(ctx, ChallengeHost(domain))
	if err != nil {
		var de *net.DNSError
		if errors.As(err, &de) && de.IsNotFound {
			return false, nil
		}
		return false, fmt.Errorf("no pude consultar el DNS de %s: %w", ChallengeHost(domain), err)
	}
	want := []byte(ChallengeValue(token))
	for _, rec := range records {
		if subtle.ConstantTimeCompare([]byte(strings.TrimSpace(rec)), want) == 1 {
			return true, nil
		}
	}
	return false, nil
}
