package vbase

import (
	"jighub/internal/auth"
	"net/url"
)

const ConfirmPath = "/ajustes/confirmar"

// confirmPasskeyFinURL es la ruta que termina la confirmación con passkey, con la página a la que volver.
func confirmPasskeyFinURL(back string) string {
	return ConfirmPath + "/passkey/fin?volver=" + url.QueryEscape(back)
}

// ConfirmField es un campo que la persona había enviado.
type ConfirmField struct {
	Name, Value string
	Secret      string // etiqueta de un secreto: no se copia a la página y se vuelve a escribir al enviar
}

// pendingPrefix separa, en el formulario del código, lo que se va a enviar después de los campos propios; de un secreto solo
// pasa el nombre, con secretPrefix.
const (
	PendingPrefix = "c."
	SecretPrefix  = "s."
)

// ConfirmVM es la pantalla «Confirma que eres tú».
type ConfirmVM struct {
	Page
	Method    auth.Proof
	Return    string
	Action    string // POST pendiente; vacío si solo hay que volver
	Fields    []ConfirmField
	Providers []ConfirmProvider
	Error     string
	Done      bool // ya se confirmó: queda seguir
}

// ConfirmProvider es una identidad de la cuenta con la que volver a entrar.
type ConfirmProvider struct{ Label, Href string }
