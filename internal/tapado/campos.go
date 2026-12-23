package tapado

import (
	"bytes"
	"encoding/json"
	"reflect"
	"slices"
	"strings"
)

// Campos tapa en lo que apunta v las cadenas de los campos con esos nombres (de Go o de json, sin mayúsculas ni «_») y de todo lo
// que cuelga de ellos. puede, si no es nil, decide si se escribe; solo se le pregunta cuando hay algo que tapar.
func Campos(v any, puede func() bool, nombres ...string) {
	w := marcha{nombres: nombres}
	w.ver(reflect.ValueOf(v), false)
	if len(w.cambios) == 0 || puede != nil && !puede() {
		return
	}
	for _, poner := range w.cambios {
		poner()
	}
}

// JSON tapa todas las cadenas de un documento. Sin nada que tapar devuelve los mismos bytes.
func JSON(raw []byte) []byte {
	if len(raw) == 0 {
		return raw
	}
	if out, ok := json1(raw, nil, true); ok {
		return out
	}
	return raw
}

func json1(raw []byte, nombres []string, todo bool) ([]byte, bool) {
	var v any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&v); err != nil {
		if !todo {
			return nil, false
		}
		s := string(raw)
		t := Texto(s)
		return []byte(t), t != s
	}
	w := marcha{nombres: nombres}
	w.ver(reflect.ValueOf(&v), todo)
	if len(w.cambios) == 0 {
		return nil, false
	}
	for _, poner := range w.cambios {
		poner()
	}
	out, err := json.Marshal(v)
	if err != nil {
		return []byte("null"), true // lo que no se puede volver a escribir no sale
	}
	return out, true
}

type marcha struct {
	nombres []string
	cambios []func()
}

func (w *marcha) nombrado(s string) bool {
	return slices.Contains(w.nombres, strings.ToLower(strings.ReplaceAll(s, "_", "")))
}

var crudo = reflect.TypeFor[json.RawMessage]()

// ver recorre v. todo: cuelga de un campo nombrado y se tapa cualquier cadena.
func (w *marcha) ver(v reflect.Value, todo bool) {
	switch v.Kind() {
	case reflect.Pointer:
		if !v.IsNil() {
			w.ver(v.Elem(), todo)
		}
	case reflect.Interface:
		if v.IsNil() {
			return
		}
		// Lo que hay dentro no se puede escribir: se trabaja en una copia y se vuelve a poner.
		cp := reflect.New(v.Elem().Type()).Elem()
		cp.Set(v.Elem())
		w.enCopia(cp, todo, func() { v.Set(cp) }, v.CanSet())
	case reflect.String:
		if s := v.String(); todo && v.CanSet() {
			if t := Texto(s); t != s {
				w.cambios = append(w.cambios, func() { v.SetString(t) })
			}
		}
	case reflect.Struct:
		for i := range v.NumField() {
			f := v.Type().Field(i)
			if !f.IsExported() {
				continue
			}
			tag, _, _ := strings.Cut(f.Tag.Get("json"), ",")
			w.ver(v.Field(i), todo || w.nombrado(f.Name) || tag != "" && w.nombrado(tag))
		}
	case reflect.Slice, reflect.Array:
		if v.Type().Elem().Kind() != reflect.Uint8 {
			for i := range v.Len() {
				w.ver(v.Index(i), todo)
			}
			return
		}
		// Bytes: un documento json (el detalle de un aviso, los datos de un evento).
		if v.Kind() == reflect.Slice && v.CanSet() && (todo || v.Type() == crudo) {
			if out, ok := json1(v.Bytes(), w.nombres, todo); ok {
				w.cambios = append(w.cambios, func() { v.SetBytes(out) })
			}
		}
	case reflect.Map:
		for _, k := range v.MapKeys() {
			cp := reflect.New(v.Type().Elem()).Elem()
			cp.Set(v.MapIndex(k))
			dentro := todo || k.Kind() == reflect.String && w.nombrado(k.String())
			w.enCopia(cp, dentro, func() { v.SetMapIndex(k, cp) }, true)
		}
	}
}

// enCopia recorre una copia de algo que no se puede escribir en su sitio y, si cambia, la devuelve a él.
func (w *marcha) enCopia(cp reflect.Value, todo bool, volver func(), se bool) {
	antes := len(w.cambios)
	w.ver(cp, todo)
	if se && len(w.cambios) > antes {
		w.cambios = append(w.cambios, volver)
	}
}
