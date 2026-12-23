package authz

// Exportar e importar issues va en el token personal, en la sesión de `jh` y, desde que se marca, en el token de un agente: a
// él además le hace falta que quien responde por él pueda hoy (marcados.go). Los ya dados no lo ganan.
func init() { TokenMarked = append(TokenMarked, IssuesExport, IssuesImport) }
