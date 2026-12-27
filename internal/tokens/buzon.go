package tokens

import (
	"context"
	"crypto/sha256"
	"encoding/json"
)

// Proof valida la prueba DPoP de una petición cuyo secreto no es un token de jighub (el buzón de las tareas lleva el del
// trabajo): prueba nueva, para este método y dirección, y devuelve la huella de la clave que la firmó. La prueba tiene que decir de qué
// token es (`ath`, RFC 9449) y ser de token. Cualquier fallo de la prueba es ErrDPoP; otro error es del almacén.
func (e *Exchanger) Proof(ctx context.Context, proof, method, htu, token string) (string, error) {
	jkt, err := e.dpop.Verify(ctx, proof, method, htu)
	if err != nil {
		return "", err
	}
	p, err := parseJWS(proof)
	if err != nil {
		return "", dpopErr("%v", err)
	}
	var sent dpopClaims
	if err := json.Unmarshal(p.payload, &sent); err != nil {
		return "", dpopErr("reclamaciones ilegibles")
	}
	if sum := sha256.Sum256([]byte(token)); sent.Ath != b64.EncodeToString(sum[:]) {
		return "", dpopErr("la prueba no es de este token (ath)") // idioma: no: lo leen la API o los registros
	}
	return jkt, nil
}
