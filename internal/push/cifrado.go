package push

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"errors"
)

const (
	recordSize = 4096
	// maxPayload es el tope de lo que se cifra. Los servicios de avisos admiten 4096 bytes de cuerpo; la cabecera y el sello
	// se llevan 103.
	maxPayload = 3500
)

// encrypt cifra la carga para un navegador (RFC 8291) en un solo registro aes128gcm (RFC 8188), con sal y par efímero nuevos.
func encrypt(plain, uaPublic, auth []byte) ([]byte, error) {
	sender, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return nil, err
	}
	return encryptWith(plain, uaPublic, auth, salt, sender)
}

// encryptWith es encrypt con la sal y el par del emisor dados: la prueba con el vector de la RFC los fija.
func encryptWith(plain, uaPublic, auth, salt []byte, sender *ecdh.PrivateKey) ([]byte, error) {
	if len(plain) > maxPayload {
		return nil, errors.New("push: la carga no cabe en un aviso") // idioma: no
	}
	ua, err := ecdh.P256().NewPublicKey(uaPublic)
	if err != nil {
		return nil, err
	}
	shared, err := sender.ECDH(ua)
	if err != nil {
		return nil, err
	}
	public := sender.PublicKey().Bytes()
	ikm, err := hkdf.Key(sha256.New, shared, auth, "WebPush: info\x00"+string(uaPublic)+string(public), 32)
	if err != nil {
		return nil, err
	}
	cek, err := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: aes128gcm\x00", 16)
	if err != nil {
		return nil, err
	}
	nonce, err := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: nonce\x00", 12)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(cek)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	// Cabecera: sal, tamaño de registro y la clave pública del emisor como identificador de clave.
	out := append([]byte(nil), salt...)
	out = binary.BigEndian.AppendUint32(out, recordSize)
	out = append(out, byte(len(public)))
	out = append(out, public...)
	// 0x02 cierra el último (y único) registro.
	return gcm.Seal(out, nonce, append(append([]byte(nil), plain...), 2), nil), nil
}
