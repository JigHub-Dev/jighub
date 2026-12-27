package sso

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"math/big"
	"strings"
	"time"

	"jighub/internal/idioma"
	"jighub/internal/textos"
)

// Claves y certificados de SAML: el par del SP (jighub frente al proveedor) y los certificados con los que firma el proveedor.

// spKeyBits y spCertLife: RSA 2048 es lo que entienden todos los proveedores; el certificado es autofirmado (el proveedor lo
// toma por su huella, no por una cadena de confianza), así que su vida solo importa para la rotación.
const (
	spKeyBits  = 2048
	spCertLife = 3 * 365 * 24 * time.Hour
)

// SPKey es el par de claves del SP: la privada firma las peticiones y descifra las aserciones cifradas; el certificado va en los metadatos.
type SPKey struct {
	Key     *rsa.PrivateKey
	CertDER []byte
	Expires time.Time
}

// GenerateSPKey crea un par de claves con un certificado autofirmado para el SP de una organización. El certificado se publica en
// los metadatos: su nombre lleva el identificador opaco, no el de la organización.
func GenerateSPKey(ref string, now time.Time) (SPKey, error) {
	key, err := rsa.GenerateKey(rand.Reader, spKeyBits)
	if err != nil {
		return SPKey{}, err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 127))
	if err != nil {
		return SPKey{}, err
	}
	exp := now.Add(spCertLife).UTC()
	tpl := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: "jighub SAML " + ref, Organization: []string{"jighub"}},
		NotBefore:             now.Add(-5 * time.Minute).UTC(),
		NotAfter:              exp,
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		return SPKey{}, err
	}
	return SPKey{Key: key, CertDER: der, Expires: exp}, nil
}

// PrivateDER es la clave privada en PKCS#8 (lo que se cifra con la clave maestra).
func (k SPKey) PrivateDER() ([]byte, error) { return x509.MarshalPKCS8PrivateKey(k.Key) }

// ParseSPKey reconstruye el par a partir de la clave privada (PKCS#8) y el certificado en base64.
func ParseSPKey(privDER []byte, certB64 string) (SPKey, error) {
	k, err := x509.ParsePKCS8PrivateKey(privDER)
	if err != nil {
		return SPKey{}, idioma.NuevoError(textos.EnjambreAccesoSpClaveIlegible)
	}
	rk, ok := k.(*rsa.PrivateKey)
	if !ok {
		return SPKey{}, idioma.NuevoError(textos.EnjambreAccesoSpClaveNoRSA)
	}
	der, err := base64.StdEncoding.DecodeString(certB64)
	if err != nil {
		return SPKey{}, idioma.NuevoError(textos.EnjambreAccesoSpCertIlegible)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return SPKey{}, idioma.NuevoError(textos.EnjambreAccesoSpCertIlegible)
	}
	if pub, ok := cert.PublicKey.(*rsa.PublicKey); !ok || pub.N.Cmp(rk.N) != 0 {
		return SPKey{}, idioma.NuevoError(textos.EnjambreAccesoSpCertAjeno)
	}
	return SPKey{Key: rk, CertDER: der, Expires: cert.NotAfter}, nil
}

// CertB64 es el certificado en base64 (lo que se guarda y va en los metadatos).
func (k SPKey) CertB64() string { return base64.StdEncoding.EncodeToString(k.CertDER) }

// CertPEM es el certificado en PEM, para descargarlo.
func CertPEM(certB64 string) string {
	der, err := base64.StdEncoding.DecodeString(certB64)
	if err != nil {
		return ""
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
}

// Fingerprint es la huella SHA-256 del certificado en base64, en hexadecimal con dos puntos («AB:CD:…»): lo que una persona compara.
func Fingerprint(certB64 string) string {
	der, err := base64.StdEncoding.DecodeString(certB64)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(der)
	h := strings.ToUpper(hex.EncodeToString(sum[:]))
	parts := make([]string, 0, len(h)/2)
	for i := 0; i+2 <= len(h); i += 2 {
		parts = append(parts, h[i:i+2])
	}
	return strings.Join(parts, ":")
}

// IDPCert es un certificado de firma del proveedor, ya leído, para mostrarlo.
type IDPCert struct {
	B64         string
	Subject     string
	NotAfter    time.Time
	Fingerprint string
}

// maxIDPCerts son los certificados que se guardan por conexión: el proveedor publica uno o dos mientras rota.
const maxIDPCerts = 5

// minRSABits es lo más pequeño que se acepta de una clave RSA del proveedor.
const minRSABits = 2048

// ParseCert lee un certificado X.509 en base64 (DER) y comprueba que su clave sirva para verificar firmas XML.
func ParseCert(b64 string) (IDPCert, *x509.Certificate, error) {
	clean := strings.Map(func(r rune) rune {
		if r == ' ' || r == '\n' || r == '\r' || r == '\t' {
			return -1
		}
		return r
	}, b64)
	der, err := base64.StdEncoding.DecodeString(clean)
	if err != nil {
		return IDPCert{}, nil, idioma.NuevoError(textos.EnjambreAccesoCertNoBase64)
	}
	c, err := x509.ParseCertificate(der)
	if err != nil {
		return IDPCert{}, nil, idioma.NuevoError(textos.EnjambreAccesoCertNoX509)
	}
	switch pub := c.PublicKey.(type) {
	case *rsa.PublicKey:
		if pub.N.BitLen() < minRSABits {
			return IDPCert{}, nil, &errDato{say: func(ctx context.Context) string {
				return textos.EnjambreAccesoCertRSACorta.T(ctx, pub.N.BitLen(), minRSABits)
			}}
		}
	default:
		if c.PublicKeyAlgorithm != x509.ECDSA {
			return IDPCert{}, nil, idioma.NuevoError(textos.EnjambreAccesoCertNiRSA)
		}
	}
	norm := base64.StdEncoding.EncodeToString(der)
	return IDPCert{B64: norm, Subject: c.Subject.CommonName, NotAfter: c.NotAfter, Fingerprint: Fingerprint(norm)}, c, nil
}

// ParseCerts lee uno o varios certificados escritos a mano: bloques PEM o base64 sin cabecera (varios, uno por línea en blanco).
func ParseCerts(text string) ([]IDPCert, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil, nil
	}
	if len(text) > 64<<10 {
		return nil, idioma.NuevoError(textos.EnjambreAccesoCertTextoLargo)
	}
	var b64s []string
	if strings.Contains(text, "-----BEGIN") {
		rest := []byte(text)
		for {
			var blk *pem.Block
			blk, rest = pem.Decode(rest)
			if blk == nil {
				break
			}
			if blk.Type != "CERTIFICATE" {
				return nil, idioma.NuevoError(textos.EnjambreAccesoCertNoPEM)
			}
			b64s = append(b64s, base64.StdEncoding.EncodeToString(blk.Bytes))
		}
		if len(b64s) == 0 {
			return nil, idioma.NuevoError(textos.EnjambreAccesoCertPEMIlegible)
		}
	} else {
		for _, part := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n\n") {
			if strings.TrimSpace(part) != "" {
				b64s = append(b64s, part)
			}
		}
	}
	return parseCertList(b64s)
}

func parseCertList(b64s []string) ([]IDPCert, error) {
	if len(b64s) > maxIDPCerts {
		return nil, &errDato{say: func(ctx context.Context) string { return textos.EnjambreAccesoCertDemasiados.T(ctx, maxIDPCerts) }}
	}
	out := make([]IDPCert, 0, len(b64s))
	seen := map[string]bool{}
	for _, b := range b64s {
		c, _, err := ParseCert(b)
		if err != nil {
			return nil, err
		}
		if !seen[c.B64] {
			seen[c.B64] = true
			out = append(out, c)
		}
	}
	return out, nil
}

// DescribeCerts lee los certificados guardados (base64) para mostrarlos; los que no se puedan leer se omiten.
func DescribeCerts(b64s []string) []IDPCert {
	out := make([]IDPCert, 0, len(b64s))
	for _, b := range b64s {
		if c, _, err := ParseCert(b); err == nil {
			out = append(out, c)
		}
	}
	return out
}
