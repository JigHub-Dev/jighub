package authz

// MembersOnly es la regla única de lo que se cuenta de una aprobación de zona: quien no es miembro ve lo mismo que un anónimo.
// Ve el resultado y la fecha; quién aprobó o rechazó, quién pidió una unión que aún espera, el número de aprobación de jig, las
// notas de la revisión y las rutas retenidas son de los miembros. Quién unió se ve donde ya lo enseña el tronco. La única
// excepción la decide quien llama: el motivo de un rechazo lo ve además quien escribió la propuesta o responde por su agente.
// Devuelve internal a quien puede verlo (sees) y "" a los demás.
func MembersOnly(sees bool, internal string) string {
	if sees {
		return internal
	}
	return ""
}
