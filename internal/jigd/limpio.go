package jigd

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
)

// Los textos que llegan de jig se guardan en la base, que no admite el carácter nulo: se sustituye al decodificar. El
// contenido de los archivos (`Content`, `Diff`, los []byte) no se toca. Lo que no es UTF-8 ya lo sustituye encoding/json.

// nulJSON es como llega el carácter nulo dentro de un JSON.
var nulJSON = []byte(`\u0000`)

// NulRefused es lo que se contesta a quien manda el carácter nulo en el texto de un cambio.
const NulRefused = "El texto lleva el carácter nulo (U+0000), que no se admite: quítalo y repite. No se escribió nada." // idioma: no (lo recibe la API; escritura lo devuelve tal cual)

const nulSubstitute = "\uFFFD"

func cleanText(s string) string { return strings.ReplaceAll(s, "\x00", nulSubstitute) }

// cleanValue limpia en el sitio los textos de una respuesta ya decodificada.
func cleanValue(v reflect.Value) {
	switch v.Kind() {
	case reflect.Pointer:
		if !v.IsNil() {
			cleanValue(v.Elem())
		}
	case reflect.Interface:
		if !v.IsNil() && v.CanSet() {
			c := reflect.New(v.Elem().Type()).Elem()
			c.Set(v.Elem())
			cleanValue(c)
			v.Set(c)
		}
	case reflect.String:
		if v.CanSet() && strings.ContainsRune(v.String(), 0) {
			v.SetString(cleanText(v.String()))
		}
	case reflect.Struct:
		for i := range v.NumField() {
			f := v.Type().Field(i)
			if f.Type.Kind() == reflect.String && (f.Name == "Content" || f.Name == "Diff") {
				continue
			}
			cleanValue(v.Field(i))
		}
	case reflect.Slice:
		if v.Type() == reflect.TypeFor[json.RawMessage]() {
			if v.CanSet() && bytes.Contains(v.Bytes(), nulJSON) {
				v.SetBytes(cleanJSON(v.Bytes()))
			}
			return
		}
		if v.Type().Elem().Kind() == reflect.Uint8 {
			return
		}
		fallthrough
	case reflect.Array:
		for i := range v.Len() {
			cleanValue(v.Index(i))
		}
	case reflect.Map:
		for it := v.MapRange(); it.Next(); {
			c := reflect.New(v.Type().Elem()).Elem()
			c.Set(it.Value())
			cleanValue(c)
			v.SetMapIndex(it.Key(), c)
		}
	}
}

// cleanJSON sustituye el carácter nulo en un JSON sin decodificar. `\\u0000` (la barra escrita) se queda.
func cleanJSON(raw []byte) []byte {
	out := make([]byte, 0, len(raw))
	for i := 0; i < len(raw); i++ {
		switch {
		case raw[i] != '\\' || i+1 == len(raw):
			out = append(out, raw[i])
		case bytes.HasPrefix(raw[i:], nulJSON):
			out = append(out, `\ufffd`...)
			i += len(nulJSON) - 1
		default:
			out = append(out, raw[i], raw[i+1])
			i++
		}
	}
	return out
}
