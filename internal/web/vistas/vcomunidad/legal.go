package vcomunidad

// LegalVM es una de las páginas legales.
type LegalVM struct {
	Version             string // vacía si no hay condiciones configuradas
	Host                string
	Owner, Address, Law string
	Contact             string // contacto de abuso y de privacidad; vacío si no se configuró
	Traffic             bool   // se cuentan las visitas a los proyectos (JIGHUB_TRAFFIC)
}
