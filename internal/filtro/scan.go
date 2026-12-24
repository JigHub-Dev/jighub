package filtro

// Lo que dicen las reglas `[scan]` de jig.toml (contrato de jig 309): los rechazos de una regla en `block` y los avisos
// `public_secret` y `scan_warn`. El texto se arma solo con la ruta, la línea y la clase, nunca con el mensaje de jig: así
// no puede salir el valor de una clave.

import (
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"

	"jighub/internal/jigd"
)

// Finding es algo que una regla `[scan]` en `block` encontró: la ruta (vacía si fue en un texto) y qué y dónde.
type Finding struct {
	Path, Why string
	excusable bool // se puede declarar en [[scan.allow]]: es de un archivo y no de la lista personal
}

// Findings son los hallazgos de un rechazo de `[scan]`; nil si el error es de otra cosa.
func Findings(err error) []Finding {
	var je *jigd.Error
	if !errors.As(err, &je) {
		return nil
	}
	var d struct {
		Reason   string `json:"reason"`
		Findings []struct {
			Path  string `json:"path"`
			Field string `json:"field"`
			Type  string `json:"type"`
			Line  int    `json:"line"`
		} `json:"findings"`
	}
	if json.Unmarshal(je.Details, &d) != nil || d.Reason != "scan" {
		return nil
	}
	var out []Finding
	for _, f := range d.Findings {
		why := kind(f.Type)
		switch {
		case f.Path == "" && f.Field != "":
			why += " en el texto «" + f.Field + "»"
			if f.Line > 0 {
				why += ", línea " + strconv.Itoa(f.Line)
			}
		case f.Line > 0:
			why += " en la línea " + strconv.Itoa(f.Line)
		}
		out = append(out, Finding{f.Path, why, f.Path != "" && f.Type != "private"})
	}
	return out
}

func scanRefusal(found []Finding) string {
	var parts []string
	for _, f := range found[:min(len(found), listed)] {
		if f.Path == "" {
			parts = append(parts, f.Why)
			continue
		}
		parts = append(parts, f.Path+": "+f.Why)
	}
	if more := len(found) - len(parts); more > 0 {
		parts = append(parts, fmt.Sprintf("y %d más", more))
	}
	msg := "No entró: lo frenan las reglas [scan] de jig.toml"
	if len(parts) > 0 {
		msg += ": " + strings.Join(parts, "; ")
	}
	switch {
	case len(found) == 0 || slices.ContainsFunc(found, func(f Finding) bool { return f.excusable }):
		return msg + ". Quítalo o, si es una falsa alarma, declara [[scan.allow]]."
	case !slices.ContainsFunc(found, func(f Finding) bool { return f.Path != "" }):
		return msg + ". Quítalo del texto y repite."
	}
	return msg + ". Quítalo y repite."
}

// kind es la clase de un hallazgo como la lee una persona; la de un patrón propio es su nombre.
func kind(t string) string {
	switch t {
	case "env":
		return ".env"
	case "key", "keys":
		return "clave"
	case "email":
		return "correo"
	case "ip":
		return "dirección IP"
	case "home":
		return "ruta de una cuenta de la máquina"
	case "people":
		return "nombre de persona"
	case "private": // de la lista de la persona: ni la palabra ni la lista llegan aquí
		return "palabra privada"
	case "out":
		return "ruta que no entra"
	case "":
		return "dato"
	}
	return t
}

// scanWarning es el texto de un aviso `public_secret` o `scan_warn`; falso si code es otro.
func scanWarning(code, file, field, class string, line int) (string, bool) {
	where := file
	switch {
	case where == "" && field != "":
		where = "Texto «" + field + "»"
		if line > 0 {
			where += ", línea " + strconv.Itoa(line)
		}
	case where != "" && line > 0:
		where += ":" + strconv.Itoa(line)
	}
	switch code {
	case "public_secret":
		if class == "" { // la ficha del cambio solo guarda la ruta
			class = "key"
			if base := strings.ToLower(path.Base(file)); base == ".env" || strings.HasPrefix(base, ".env.") {
				class = "env"
			}
		}
		return where + ": " + kind(class) + " en un proyecto público; cualquiera puede verlo. Cambia las claves; para no avisar: [scan] public_warning_off", true
	case "scan_warn":
		found, next := "lo marcó una regla [scan] en warn", "Quítalo o declara [[scan.allow]]"
		if class != "" {
			found = kind(class) + ", regla [scan] en warn"
		}
		switch {
		case class == "private":
			found, next = "palabra privada", "Quítala"
		case file == "" && field != "":
			next = "No escribas ese dato en los textos del cambio"
		}
		return where + ": " + found + ". " + next, true
	}
	return "", false
}
