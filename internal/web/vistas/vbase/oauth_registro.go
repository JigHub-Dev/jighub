package vbase

// OAuthRegVM es el estado del registro dinámico en el panel.
const oauthRegVar = "JIGHUB_OAUTH_DYNAMIC_REGISTRATION" // idioma: no, nombre de una variable

type OAuthRegVM struct {
	Open    bool
	Forced  bool // lo fija JIGHUB_OAUTH_DYNAMIC_REGISTRATION: el interruptor no manda
	Clients int
}
