package authz

// Exportar el proyecto entero también va en un token personal o de agente, marcado al crearlo. La historia del código no: se
// pide solo en la web.
func init() { TokenMarked = append(TokenMarked, ProjectExport) }
