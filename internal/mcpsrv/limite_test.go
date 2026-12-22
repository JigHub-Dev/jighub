package mcpsrv

import (
	"strings"
	"testing"
)

// Ataque: una lista de millones de objetos vacíos en los argumentos.
func TestAttackHugeArrayInMessage(t *testing.T) {
	if !tooManyValues([]byte(`{"files":[` + strings.Repeat("{},", maxValues) + `{}]}`)) {
		t.Fatal("debía cortar la lista")
	}
	// El contenido de un archivo no cuenta, por muchas comas y llaves que traiga.
	if tooManyValues([]byte(`{"files":[{"path":"a.go","content":"\\\"` + strings.Repeat("{,[", maxValues) + `"}]}`)) {
		t.Fatal("lo que va dentro de una cadena no cuenta")
	}
}
