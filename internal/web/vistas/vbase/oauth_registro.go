package vbase

// OAuthRegVM es el estado del registro dinámico en el panel.
type OAuthRegVM struct {
	Open    bool
	Forced  bool // lo fija JIGHUB_OAUTH_DYNAMIC_REGISTRATION: el interruptor no manda
	Clients int
}
