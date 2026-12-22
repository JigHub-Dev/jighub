package mcpsrv

import "jighub/internal/tope"

// maxValues es cuántos valores admite un mensaje. El SDK decodifica los argumentos enteros antes de validar nada: 13 MiB de
// `[{},{},…]` serían millones de objetos en memoria. 400 archivos con sus campos caben de sobra.
const maxValues = 10_000

// MaxBody es el mensaje más grande: la capa de la web deja pasar ese mismo tope a /mcp.
const MaxBody = 13 << 20

// Desde aquí un mensaje aparta memoria (tope.Heavy), cuando ya llegó entero.
const bigBody = 256 << 10

// messageMemory: el mensaje se lee, se decodifica y se vuelve a codificar para la llamada interna. n es su Content-Length (-1 si
// no se sabe).
func messageMemory(n int64) int64 {
	if n < 0 || n > MaxBody {
		n = MaxBody
	}
	return min(32<<20+6*n, tope.Heavy.Max())
}

// MemoryWeights es lo que aparta un mensaje grande, para comprobar que cabe.
func MemoryWeights() []tope.Weight {
	return []tope.Weight{{Name: "mensaje grande de /mcp", Min: messageMemory(bigBody), Max: messageMemory(-1)}}
}

// tooManyValues cuenta, sin decodificar, lo que abre un valor nuevo fuera de las cadenas.
func tooManyValues(body []byte) bool {
	n, inString := 0, false
	for i := 0; i < len(body); i++ {
		switch c := body[i]; {
		case inString && c == '\\':
			i++
		case c == '"':
			inString = !inString
		case !inString && (c == '{' || c == '[' || c == ','):
			if n++; n > maxValues {
				return true
			}
		}
	}
	return false
}
