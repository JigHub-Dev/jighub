// Package secret genera y guarda secretos de acceso (tokens, invitaciones): aleatorios, con prefijo reconocible y
// guardados solo como SHA-256.
package secret

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"math/big"
	"strings"
)

const alphabet = "0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ"

// Random devuelve n caracteres alfanuméricos de un generador criptográfico (sin sesgo de módulo).
func Random(n int) string {
	var b strings.Builder
	max := big.NewInt(int64(len(alphabet)))
	for i := 0; i < n; i++ {
		v, err := rand.Int(rand.Reader, max)
		if err != nil {
			panic("sin aleatoriedad del sistema: " + err.Error())
		}
		b.WriteByte(alphabet[v.Int64()])
	}
	return b.String()
}

// New devuelve un secreto con prefijo, por ejemplo New("jh_pat_", 40): ~238 bits de entropía. Los escáneres de secretos
// reconocen el prefijo.
func New(prefix string, n int) string { return prefix + Random(n) }

// Hash es el SHA-256 con el que se guarda el secreto. El secreto tiene tanta entropía que no hace falta un KDF lento.
func Hash(s string) []byte {
	h := sha256.Sum256([]byte(s))
	return h[:]
}

// Equal compara dos valores en tiempo constante.
func Equal(a, b []byte) bool { return subtle.ConstantTimeCompare(a, b) == 1 }
