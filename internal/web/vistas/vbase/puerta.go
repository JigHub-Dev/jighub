package vbase

import (
	"jighub/internal/auth"
	"jighub/internal/store"
)

const (
	SignupCodeCookie  = "jighub_codigo_alta"
	RecoverCodeCookie = "jighub_codigo_recuperar"
	RecoverCookie     = "jighub_recuperar"
	// freshReturnCookie marca que la dirección a la que volver la acaba de dejar una ruta protegida: la página desde la que
	// se pulsó no la pisa.
	FreshReturnCookie = "jighub_volver_reciente"

	// viaEmail es la entrada por código de correo en la verificación en dos pasos.
	ViaEmail = "correo"
)

// SignupVM es la pantalla de crear cuenta.
type SignupVM struct {
	AuthPage
	Mail        bool // se puede crear con un código al correo
	Full        bool // el registro abierto llegó a su tope de cuentas
	Email       string
	EmailError  string
	InviteError string
}

// EmailCodeVM es la pantalla donde se escribe el código recibido.
type EmailCodeVM struct {
	AuthPage
	Purpose string
	Email   string
	Error   string
}

func CodePaths(purpose string) (cookie, start, code, next string) {
	if purpose == auth.CodeSignup {
		return SignupCodeCookie, "/registro", "/registro/codigo", "/registro/cuenta"
	}
	return RecoverCodeCookie, "/recuperar", "/recuperar/codigo", "/recuperar/cuenta"
}

func codeAction(purpose string) string {
	_, _, code, _ := CodePaths(purpose)
	return code
}

// SignupAccountVM es el último paso del alta con correo.
type SignupAccountVM struct {
	AuthPage
	Email string
}

// RecoverVM es la página de recuperar el acceso.
type RecoverVM struct {
	AuthPage
	Mail       bool
	Email      string
	EmailError string
	SignedIn   bool
}

// RecoverAccountsVM es la elección de cuenta cuando una dirección demuestra varias.
type RecoverAccountsVM struct {
	AuthPage
	Accounts []store.User
}

// RecoverPasskeyVM es el último paso de recuperar: la passkey nueva.
type RecoverPasskeyVM struct {
	AuthPage
	Handle string
}
