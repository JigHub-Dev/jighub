// Package secretbox cifra secretos guardados en la base (claves de firma, secretos de segundo factor) con la clave
// maestra de la instalación: AES-256-GCM con un nonce aleatorio por valor y un dato asociado (aad) que ata el texto
// cifrado a su fila, de modo que copiarlo a otra fila no se puede abrir.
package secretbox

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// LoadMasterKey devuelve la clave maestra de la instalación. Sale de `fromEnv` (32 bytes en base64, variable
// JIGHUB_SECRET_KEY) o, si está vacía, de `dir/secret.key`, que se crea con permisos 0600 la primera vez. Perder esa
// clave obliga a rotar las claves de firma (los tokens de 5 minutos se vuelven a pedir sin más) y deja sin abrir los
// secretos de segundo factor (cada persona vuelve a configurar su 2FA con un código de recuperación).
func LoadMasterKey(fromEnv, dir string) ([]byte, error) {
	if fromEnv != "" {
		k, err := base64.StdEncoding.DecodeString(fromEnv)
		if err != nil || len(k) != 32 {
			return nil, errors.New("JIGHUB_SECRET_KEY debe ser 32 bytes en base64 (por ejemplo: openssl rand -base64 32)")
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
	if b, err := os.ReadFile(path); err == nil {
		k, err := base64.StdEncoding.DecodeString(string(b))
		if err != nil || len(k) != 32 {
			return nil, fmt.Errorf("%s está dañado: bórralo para generar uno nuevo (rotará las claves de firma)", path)
		}
		return k, nil
	}
	k := make([]byte, 32)
	if _, err := rand.Read(k); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	if err := os.WriteFile(path, []byte(base64.StdEncoding.EncodeToString(k)), 0o600); err != nil {
		return nil, fmt.Errorf("no pude guardar %s: %w", path, err)
	}
	return k, nil
}

// ErrSinClave dice que no hay clave maestra donde se la espera.
var ErrSinClave = errors.New("falta la clave de cifrado: no hay JIGHUB_SECRET_KEY ni el archivo secret.key en la carpeta de datos")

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

// Open descifra lo que Seal produjo con el mismo aad.
func Open(master []byte, aad string, sealed []byte) ([]byte, error) {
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
