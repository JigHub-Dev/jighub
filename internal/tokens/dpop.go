package tokens

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/store"
)

// dpopClaims son las reclamaciones de una prueba DPoP (RFC 9449 §4.2).
type dpopClaims struct {
	Jti string `json:"jti"`
	Htm string `json:"htm"`
	Htu string `json:"htu"`
	Iat int64  `json:"iat"`
	Ath string `json:"ath,omitempty"`
}

// dpopWindow es la tolerancia de reloj de `iat`; la prueba se recuerda ese tiempo (por dos) para frenar repeticiones.
const dpopWindow = 2 * time.Minute

// ReplayStore recuerda las pruebas ya usadas. Use devuelve false si `key` ya estaba (una repetición).
type ReplayStore interface {
	Use(ctx context.Context, key []byte, expires time.Time) (bool, error)
}

// pgReplay guarda las pruebas en PostgreSQL: varias réplicas de jighub rechazan la misma repetición.
type pgReplay struct{ q store.Querier }

func (p pgReplay) Use(ctx context.Context, key []byte, expires time.Time) (bool, error) {
	n, err := p.q.UseDPoPProof(ctx, store.UseDPoPProofParams{Key: key, ExpiresAt: pgtype.Timestamptz{Time: expires, Valid: true}})
	return n == 1, err
}

// DPoPVerifier valida pruebas DPoP y rechaza las repetidas.
type DPoPVerifier struct {
	now    func() time.Time
	replay ReplayStore
}

// NewDPoPVerifier crea el validador.
func NewDPoPVerifier(replay ReplayStore) *DPoPVerifier {
	return &DPoPVerifier{now: time.Now, replay: replay}
}

// ErrDPoP es un fallo de una prueba DPoP.
var ErrDPoP = errors.New("prueba DPoP no válida") // idioma: no: lo lee la API

// ErrDPoPHtu es el ErrDPoP de una prueba firmada para otra dirección: quien responde puede decir cuál es la suya.
var ErrDPoPHtu = fmt.Errorf("%w: htu no coincide", ErrDPoP) // idioma: no: lo lee la API

func dpopErr(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrDPoP, fmt.Sprintf(format, a...))
}

// Verify valida la cabecera `DPoP` de una petición (método y URL sin consulta) y devuelve la huella de la clave del
// cliente, con la que se liga el token (`cnf.jkt`). Un error que no es ErrDPoP es del almacén, no de la prueba.
func (v *DPoPVerifier) Verify(ctx context.Context, proof, method, htu string) (string, error) {
	jkt, _, err := v.VerifyKey(ctx, proof, method, htu)
	return jkt, err
}

// VerifyKey es Verify y además devuelve la clave pública del cliente (solo los miembros que la identifican).
func (v *DPoPVerifier) VerifyKey(ctx context.Context, proof, method, htu string) (string, JWK, error) {
	var none JWK
	p, err := parseJWS(proof)
	if err != nil {
		return "", none, dpopErr("%v", err)
	}
	if p.hdr.Typ != TypDPoP {
		return "", none, dpopErr("typ debe ser %s", TypDPoP)
	}
	if p.hdr.JWK == nil {
		return "", none, dpopErr("falta la clave pública en la cabecera") // idioma: no: lo lee la API
	}
	pub, alg, err := p.hdr.JWK.publicKey()
	if err != nil {
		return "", none, dpopErr("%v", err)
	}
	// Una clave privada incrustada en el JWK nunca es válida.
	var raw struct {
		JWK map[string]any `json:"jwk"`
	}
	if hb, e := b64.DecodeString(strings.SplitN(proof, ".", 2)[0]); e == nil && json.Unmarshal(hb, &raw) == nil {
		if _, has := raw.JWK["d"]; has {
			return "", none, dpopErr("el JWK lleva una clave privada") // idioma: no: lo lee la API
		}
	}
	if err := p.verify(pub, alg); err != nil {
		return "", none, dpopErr("%v", err)
	}
	var c dpopClaims
	if err := json.Unmarshal(p.payload, &c); err != nil {
		return "", none, dpopErr("reclamaciones ilegibles")
	}
	if c.Jti == "" || len(c.Jti) > 200 {
		return "", none, dpopErr("falta jti")
	}
	if !strings.EqualFold(c.Htm, method) {
		return "", none, dpopErr("htm no coincide") // idioma: no: lo lee la API
	}
	if c.Htu != htu {
		return "", none, ErrDPoPHtu
	}
	now := v.now()
	if d := now.Sub(time.Unix(c.Iat, 0)); d > dpopWindow || d < -dpopWindow {
		return "", none, dpopErr("iat fuera de la ventana") // idioma: no: lo lee la API
	}
	jkt, err := p.hdr.JWK.Thumbprint()
	if err != nil {
		return "", none, dpopErr("%v", err)
	}
	key := sha256.Sum256([]byte(jkt + "|" + c.Jti))
	fresh, err := v.replay.Use(ctx, key[:], now.Add(2*dpopWindow))
	if err != nil {
		return "", none, fmt.Errorf("anti-replay de DPoP: %w", err) // idioma: no: lo lee la API
	}
	if !fresh {
		return "", none, dpopErr("prueba repetida")
	}
	k := p.hdr.JWK
	return jkt, JWK{Kty: k.Kty, Crv: k.Crv, X: k.X, Y: k.Y}, nil
}
