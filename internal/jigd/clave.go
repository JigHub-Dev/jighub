package jigd

import (
	"strconv"

	"github.com/google/uuid"
)

// ProjectKey es la clave en las cachés de lo leído de jig para una fila de jighub. jig deja borrar un proyecto y crear otro con el
// mismo nombre, así que el nombre solo no dice qué se leyó: cuentan también la fila y la fecha de creación que se anotó. Empieza por
// el nombre, así que descartar por prefijo de nombre sigue valiendo.
func ProjectKey(row uuid.UUID, name string, createdMs *int64) string {
	k := name + "#" + row.String()
	if createdMs != nil {
		k += "." + strconv.FormatInt(*createdMs, 10)
	}
	return k
}
