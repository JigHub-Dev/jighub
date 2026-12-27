// Package secretbox cifra secretos guardados en la base (claves de firma, secretos de segundo factor) con la clave
// maestra de la instalación: AES-256-GCM con un nonce aleatorio por valor y un dato asociado (aad) que ata el texto
// cifrado a su fila, de modo que copiarlo a otra fila no se puede abrir.
package secretbox

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// LoadMasterKey devuelve la clave maestra de la instalación. Sale de `fromEnv` (32 bytes en base64, variable
// JIGHUB_SECRET_KEY) o, si está vacía, de `dir/secret.key`, que se crea con permisos 0600 la primera vez. Perder esa
// clave obliga a rotar las claves de firma (los tokens de 5 minutos se vuelven a pedir sin más) y deja sin abrir los
// secretos de segundo factor (cada persona vuelve a configurar su 2FA con un código de recuperación).
func LoadMasterKey(fromEnv, dir string) ([]byte, error) {
	if fromEnv != "" {
		k, err := base64.StdEncoding.DecodeString(fromEnv)
		if err != nil || len(k) != 32 {
			return nil, errors.New("JIGHUB_SECRET_KEY debe ser 32 bytes en base64 (por ejemplo: openssl rand -base64 32)") // idioma: no: arranque, para quien opera
		}
		return k, nil
	}
	if dir == "" { // sin carpeta de datos (pruebas): clave efímera, solo vive en este proceso
		k := make([]byte, 32)
		if _, err := rand.Read(k); err != nil {
			return nil, err
		}
		return k, nil
	}
	path := filepath.Join(dir, "secret.key")
	b, leer := os.ReadFile(path)
	if leer == nil {
		k, err := base64.StdEncoding.DecodeString(string(b))
		if err != nil || len(k) != 32 {
			return nil, fmt.Errorf("%s está dañado: repón el de un respaldo (docs/DESPLIEGUE.md, «Se perdió la clave de cifrado»)", path) // idioma: no: arranque, para quien opera
		}
		return k, nil
	}
	k := make([]byte, 32)
	if _, err := rand.Read(k); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("no se puede crear la carpeta de datos (JIGHUB_DATA_DIR): da permiso al usuario con el que corre jighub o pon otra: %w", err) // idioma: no: arranque, para quien opera
	}
	if err := os.WriteFile(path, []byte(base64.StdEncoding.EncodeToString(k)), 0o600); err != nil {
		if !errors.Is(leer, os.ErrNotExist) { // el archivo está y este usuario no lo puede leer
			return nil, fmt.Errorf("no se puede leer la clave de la carpeta de datos (JIGHUB_DATA_DIR): da permiso de lectura al usuario con el que corre jighub: %w", leer) // idioma: no: arranque, para quien opera
		}
		return nil, fmt.Errorf("no pude guardar %s: da permiso de escritura en la carpeta de datos (JIGHUB_DATA_DIR) al usuario con el que corre jighub: %w", path, err) // idioma: no: arranque, para quien opera
	}
	return k, nil
}

// ErrSinClave dice que no hay clave maestra donde se la espera.
var ErrSinClave = errors.New("falta la clave de cifrado: no hay JIGHUB_SECRET_KEY ni el archivo secret.key en la carpeta de datos. " + //
	"Pon la JIGHUB_SECRET_KEY de «jighub serve», o ejecuta la orden con su mismo usuario y JIGHUB_DATA_DIR") // idioma: no: arranque, para quien opera

// LoadExistingMasterKey es LoadMasterKey sin generar nada: para cuando ya hay datos que una clave nueva no abriría.
func LoadExistingMasterKey(fromEnv, dir string) ([]byte, error) {
	if fromEnv == "" {
		if dir == "" {
			return nil, ErrSinClave
		}
		if _, err := os.Stat(filepath.Join(dir, "secret.key")); errors.Is(err, os.ErrNotExist) {
			return nil, ErrSinClave
		}
	}
	return LoadMasterKey(fromEnv, dir)
}

// Seal cifra plain con la clave maestra. El resultado es nonce || texto cifrado.
func Seal(master []byte, aad string, plain []byte) ([]byte, error) {
	gcm, err := newGCM(master)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return gcm.Seal(nonce, nonce, plain, []byte(aad)), nil
}

// anteriores guarda, por clave actual, la que se está retirando (DeclararAnterior).
var anteriores sync.Map // string(actual) -> []byte

// DeclararAnterior registra la clave que se está cambiando (JIGHUB_SECRET_KEY_ANTERIOR): mientras esté declarada, lo cifrado
// o firmado con ella sigue abriendo y valiendo, y todo lo nuevo sale con la actual. Así no hay ningún momento en que algo no
// se pueda abrir. Sin anterior no hace nada.
func DeclararAnterior(actualEnv, anteriorEnv string) error {
	if anteriorEnv == "" {
		return nil
	}
	if actualEnv == "" {
		return errors.New("JIGHUB_SECRET_KEY_ANTERIOR solo vale con JIGHUB_SECRET_KEY: la clave nueva no puede salir de secret.key") // idioma: no: arranque, para quien opera
	}
	actual, err := LoadMasterKey(actualEnv, "")
	if err != nil {
		return err
	}
	anterior, err := base64.StdEncoding.DecodeString(anteriorEnv)
	if err != nil || len(anterior) != 32 {
		return errors.New("JIGHUB_SECRET_KEY_ANTERIOR debe ser 32 bytes en base64") // idioma: no: arranque, para quien opera
	}
	if bytes.Equal(actual, anterior) {
		return errors.New("JIGHUB_SECRET_KEY_ANTERIOR es la misma que JIGHUB_SECRET_KEY") // idioma: no: arranque, para quien opera
	}
	anteriores.Store(string(actual), anterior)
	return nil
}

// Claves devuelve la clave y, si se está rotando, la anterior. Es para abrir y verificar: cifrar y firmar, solo con la primera.
func Claves(master []byte) [][]byte {
	if anterior, ok := anteriores.Load(string(master)); ok {
		return [][]byte{master, anterior.([]byte)}
	}
	return [][]byte{master}
}

// Open descifra lo que Seal produjo con el mismo aad, con la clave o con la anterior si se está rotando.
func Open(master []byte, aad string, sealed []byte) ([]byte, error) {
	var first error
	for _, k := range Claves(master) {
		plain, err := OpenStrict(k, aad, sealed)
		if err == nil {
			return plain, nil
		}
		if first == nil {
			first = err
		}
	}
	return nil, first
}

// OpenStrict descifra solo con esa clave: para saber con cuál está cifrado algo (internal/rotarsecreto).
func OpenStrict(master []byte, aad string, sealed []byte) ([]byte, error) {
	gcm, err := newGCM(master)
	if err != nil {
		return nil, err
	}
	if len(sealed) < gcm.NonceSize() {
		return nil, errors.New("valor cifrado truncado")
	}
	return gcm.Open(nil, sealed[:gcm.NonceSize()], sealed[gcm.NonceSize():], []byte(aad))
}

func newGCM(master []byte) (cipher.AEAD, error) {
	blk, err := aes.NewCipher(master)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(blk)
}

// CleanToken quita lo que rodea a un token pegado; false si no puede serlo: demasiado largo o con espacios o saltos en medio.
func CleanToken(t string) (string, bool) {
	t = strings.TrimSpace(t)
	if len(t) > 4096 || strings.ContainsAny(t, "\r\n\x00 \t") {
		return "", false
	}
	return t, true
}
