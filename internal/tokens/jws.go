package tokens

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"strings"
)

// Algoritmos JOSE. «Ed25519» es el identificador completamente especificado de RFC 9864; el ambiguo «EdDSA» no se
// emite ni se acepta.
const (
	AlgEd25519 = "Ed25519"
	AlgES256   = "ES256"
)

// Tipos de cabecera `typ`.
const (
	TypAccessToken = "at+jwt"   // RFC 9068
	TypDPoP        = "dpop+jwt" // RFC 9449
)

var b64 = base64.RawURLEncoding

// JWK es una clave pública en formato JWK (solo OKP/Ed25519 y EC/P-256).
type JWK struct {
	Kty string `json:"kty"`
	Crv string `json:"crv,omitempty"`
	X   string `json:"x,omitempty"`
	Y   string `json:"y,omitempty"`
	Kid string `json:"kid,omitempty"`
	Use string `json:"use,omitempty"`
	Alg string `json:"alg,omitempty"`
}

// JWKS es un conjunto de claves públicas.
type JWKS struct {
	Keys []JWK `json:"keys"`
}

// Thumbprint es la huella de RFC 7638 (SHA-256, base64url), sin `kid`, `use` ni `alg`.
func (k JWK) Thumbprint() (string, error) {
	var canon string
	switch k.Kty {
	case "OKP":
		if k.Crv != "Ed25519" || k.X == "" {
			return "", errors.New("clave OKP no admitida") // idioma: no: lo leen la API o los registros
		}
		canon = fmt.Sprintf(`{"crv":%q,"kty":"OKP","x":%q}`, k.Crv, k.X)
	case "EC":
		if k.Crv != "P-256" || k.X == "" || k.Y == "" {
			return "", errors.New("clave EC no admitida") // idioma: no: lo leen la API o los registros
		}
		canon = fmt.Sprintf(`{"crv":%q,"kty":"EC","x":%q,"y":%q}`, k.Crv, k.X, k.Y)
	default:
		return "", errors.New("tipo de clave no admitido") // idioma: no: lo leen la API o los registros
	}
	sum := sha256.Sum256([]byte(canon))
	return b64.EncodeToString(sum[:]), nil
}

// jwkOfEd25519 arma el JWK público de una clave Ed25519.
func jwkOfEd25519(pub ed25519.PublicKey) JWK {
	return JWK{Kty: "OKP", Crv: "Ed25519", X: b64.EncodeToString(pub)}
}

// publicKey convierte un JWK en una clave pública para verificar.
func (k JWK) publicKey() (any, string, error) {
	switch k.Kty {
	case "OKP":
		if k.Crv != "Ed25519" {
			return nil, "", errors.New("curva no admitida") // idioma: no: lo leen la API o los registros
		}
		x, err := b64.DecodeString(k.X)
		if err != nil || len(x) != ed25519.PublicKeySize {
			return nil, "", errors.New("clave Ed25519 mal formada")
		}
		return ed25519.PublicKey(x), AlgEd25519, nil
	case "EC":
		if k.Crv != "P-256" {
			return nil, "", errors.New("curva no admitida") // idioma: no: lo leen la API o los registros
		}
		x, errx := b64.DecodeString(k.X)
		y, erry := b64.DecodeString(k.Y)
		if errx != nil || erry != nil || len(x) != 32 || len(y) != 32 {
			return nil, "", errors.New("clave EC mal formada")
		}
		pub := &ecdsa.PublicKey{Curve: elliptic.P256(), X: new(big.Int).SetBytes(x), Y: new(big.Int).SetBytes(y)}
		if !pub.Curve.IsOnCurve(pub.X, pub.Y) {
			return nil, "", errors.New("el punto no está en la curva") // idioma: no: lo leen la API o los registros
		}
		return pub, AlgES256, nil
	}
	return nil, "", errors.New("tipo de clave no admitido") // idioma: no: lo leen la API o los registros
}

// header es la cabecera de un JWS compacto.
type header struct {
	Alg string `json:"alg"`
	Typ string `json:"typ,omitempty"`
	Kid string `json:"kid,omitempty"`
	JWK *JWK   `json:"jwk,omitempty"`
}

// signEd25519 firma un JWS compacto con Ed25519.
func signEd25519(h header, claims any, priv ed25519.PrivateKey) (string, error) {
	h.Alg = AlgEd25519
	hb, err := json.Marshal(h)
	if err != nil {
		return "", err
	}
	cb, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}
	input := b64.EncodeToString(hb) + "." + b64.EncodeToString(cb)
	return input + "." + b64.EncodeToString(ed25519.Sign(priv, []byte(input))), nil
}

// parsed es un JWS compacto separado en partes, con la firma aún sin comprobar.
type parsed struct {
	hdr     header
	payload []byte
	input   string
	sig     []byte
}

func parseJWS(tok string) (parsed, error) {
	var p parsed
	parts := strings.Split(tok, ".")
	if len(parts) != 3 || len(tok) > 16<<10 {
		return p, errors.New("no es un JWS compacto") // idioma: no: lo leen la API o los registros
	}
	hb, err := b64.DecodeString(parts[0])
	if err != nil {
		return p, errors.New("cabecera ilegible")
	}
	if err := json.Unmarshal(hb, &p.hdr); err != nil {
		return p, errors.New("cabecera ilegible")
	}
	if p.payload, err = b64.DecodeString(parts[1]); err != nil {
		return p, errors.New("contenido ilegible")
	}
	if p.sig, err = b64.DecodeString(parts[2]); err != nil {
		return p, errors.New("firma ilegible")
	}
	p.input = parts[0] + "." + parts[1]
	return p, nil
}

// verify comprueba la firma con la clave dada. El algoritmo lo fija la clave, no la cabecera: una cabecera que dice otra
// cosa (none, HS256, EdDSA) se rechaza, no se «adapta».
func (p parsed) verify(pub any, alg string) error {
	if p.hdr.Alg != alg {
		return fmt.Errorf("algoritmo %q no admitido", p.hdr.Alg) // idioma: no: lo leen la API o los registros
	}
	switch k := pub.(type) {
	case ed25519.PublicKey:
		if alg != AlgEd25519 || !ed25519.Verify(k, []byte(p.input), p.sig) {
			return errors.New("firma incorrecta")
		}
	case *ecdsa.PublicKey:
		if alg != AlgES256 || len(p.sig) != 64 {
			return errors.New("firma incorrecta")
		}
		h := sha256.Sum256([]byte(p.input))
		r, s := new(big.Int).SetBytes(p.sig[:32]), new(big.Int).SetBytes(p.sig[32:])
		if !ecdsa.Verify(k, h[:], r, s) {
			return errors.New("firma incorrecta")
		}
	default:
		return errors.New("clave no admitida") // idioma: no: lo leen la API o los registros
	}
	return nil
}
