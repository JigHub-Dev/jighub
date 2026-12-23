package vbase

// OAuthFailVM es una petición de autorización que no vale, de una aplicación cuya dirección de retorno sí es la registrada.
type OAuthFailVM struct {
	AuthPage
	Detail string
	Host   string // a dónde lleva el enlace
	To     string
}
