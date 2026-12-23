package vadmin

// AdminOrgSpace es el espacio de una organización. Person no vacío: en un plan base sin tope a mano lo de la organización
// cuenta en el espacio de quien la creó.
type AdminOrgSpace struct {
	Used, Limit string
	Person      string
	Error       bool
}
