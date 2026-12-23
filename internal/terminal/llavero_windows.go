package terminal

// El Administrador de credenciales de Windows (advapi32): una credencial genérica por servidor, que se queda en esta máquina
// y solo lee la cuenta que la guardó. En una sesión por red (SSH, un servicio) Windows no deja usarlo: cada llamada falla y
// la sesión va al archivo.

import (
	"bytes"
	"errors"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	credencialGenerica = 1 // CRED_TYPE_GENERIC
	credencialLocal    = 2 // CRED_PERSIST_LOCAL_MACHINE: no viaja con el perfil a otra máquina
	credencialMaxima   = 5 * 512
)

var (
	advapi32   = windows.NewLazySystemDLL("advapi32.dll")
	credRead   = advapi32.NewProc("CredReadW")
	credWrite  = advapi32.NewProc("CredWriteW")
	credDelete = advapi32.NewProc("CredDeleteW")
	credFree   = advapi32.NewProc("CredFree")
)

// credencial es CREDENTIALW.
type credencial struct {
	Flags              uint32
	Type               uint32
	TargetName         *uint16
	Comment            *uint16
	LastWritten        windows.Filetime
	CredentialBlobSize uint32
	CredentialBlob     *byte
	Persist            uint32
	AttributeCount     uint32
	Attributes         uintptr
	TargetAlias        *uint16
	UserName           *uint16
}

type administradorDeCredenciales struct{}

func init() { llaveroNativo = administradorDeCredenciales{} }

// preparar comprueba que la función está antes de llamarla (sin esto, Call entra en pánico) y convierte el nombre.
func preparar(proc *windows.LazyProc, nombre string) (*uint16, error) {
	if err := proc.Find(); err != nil {
		return nil, err
	}
	return windows.UTF16PtrFromString(nombre)
}

func (administradorDeCredenciales) leer(nombre string) ([]byte, error) {
	destino, err := preparar(credRead, nombre)
	if err != nil {
		return nil, err
	}
	if err := credFree.Find(); err != nil {
		return nil, err
	}
	var c *credencial
	bien, _, err := credRead.Call(uintptr(unsafe.Pointer(destino)), credencialGenerica, 0, uintptr(unsafe.Pointer(&c)))
	if bien == 0 {
		if errors.Is(err, windows.ERROR_NOT_FOUND) {
			return nil, errSinEntrada
		}
		return nil, err
	}
	defer credFree.Call(uintptr(unsafe.Pointer(c)))
	if c.CredentialBlobSize == 0 || c.CredentialBlob == nil {
		return nil, errSinEntrada
	}
	return bytes.Clone(unsafe.Slice(c.CredentialBlob, c.CredentialBlobSize)), nil
}

func (administradorDeCredenciales) escribir(nombre, cuenta string, secreto []byte) error {
	if len(secreto) == 0 || len(secreto) > credencialMaxima {
		return errors.New("la sesión no cabe en una credencial")
	}
	destino, err := preparar(credWrite, nombre)
	if err != nil {
		return err
	}
	usuario, err := windows.UTF16PtrFromString(cuenta)
	if err != nil {
		return err
	}
	c := credencial{Type: credencialGenerica, TargetName: destino, UserName: usuario, Persist: credencialLocal,
		CredentialBlobSize: uint32(len(secreto)), CredentialBlob: &secreto[0]}
	bien, _, err := credWrite.Call(uintptr(unsafe.Pointer(&c)), 0)
	if bien == 0 {
		return err
	}
	return nil
}

func (administradorDeCredenciales) borrar(nombre string) error {
	destino, err := preparar(credDelete, nombre)
	if err != nil {
		return err
	}
	bien, _, err := credDelete.Call(uintptr(unsafe.Pointer(destino)), credencialGenerica, 0)
	if bien == 0 && !errors.Is(err, windows.ERROR_NOT_FOUND) {
		return err
	}
	return nil
}
