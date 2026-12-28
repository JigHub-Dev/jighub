package vbase

// CuentaFirma es una cuenta en la firma de un cambio. Handle vacío: no hay ninguna enlazada.
type CuentaFirma struct {
	Handle string
	Href   string // vacío si quien mira no puede abrir el perfil
	Agente bool
}

// AutoriaCambio es de qué cuentas es un @N.
type AutoriaCambio struct {
	Autor, Unio CuentaFirma
	Con         []string // quienes además aportaron a la propuesta de la que vino
	// AprobadaPorSugerencia: quienes la aprobaron habiendo sugerido parte, porque no había nadie más.
	AprobadaPorSugerencia []string
}
