// Package filtro dice con palabras lo que jig no deja entrar en el tronco (solo entra código fuente, y con tope de tamaño) y lo
// que deja entrar con aviso (docs/PROTOCOLO.md de jig, «Solo entra código fuente»). jighub no filtra nada por su cuenta: traduce
// lo que contesta jig.
package filtro

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"jighub/internal/jigd"
	"jighub/internal/quota"
)

// listed es cuántos archivos se nombran en un mensaje.
const listed = 3

type file struct {
	Path string `json:"path"`
	Why  string `json:"why"`
	Fix  string `json:"fix"`
}

var tooBig = regexp.MustCompile(`^ocupa (\d+) bytes y el tope es (\d+) `)

// plain escribe los tamaños como los lee una persona.
func plain(why string) string {
	m := tooBig.FindStringSubmatch(why)
	if m == nil {
		return why
	}
	size, err1 := strconv.ParseInt(m[1], 10, 64)
	max, err2 := strconv.ParseInt(m[2], 10, 64)
	if err1 != nil || err2 != nil {
		return why
	}
	return "ocupa " + quota.Size(size) + " y el máximo por archivo es " + quota.Size(max)
}

// Why es el porqué de un archivo rechazado, con los tamaños como los lee una persona.
func Why(why string) string { return plain(why) }

// Refusal es el texto para la persona de un rechazo del filtro, del tope por cambio o de la falta de espacio. Falso: el error
// es de otra cosa.
func Refusal(err error) (string, bool) {
	var je *jigd.Error
	if !errors.As(err, &je) {
		return "", false
	}
	if jigd.TooManyProjects(err) {
		return jigd.TooManyProjectsMessage, true
	}
	if je.Code == "QuotaExceeded" {
		return "No entró: no queda espacio para este cambio. Para hacer sitio borra adjuntos o la copia de tus propuestas cerradas o unidas (Ajustes → Espacio). Si borras un proyecto, la copia que se guarda de él sigue contando hasta que caduca; quitar archivos del código no libera, y nada se borra solo.", true
	}
	var d struct {
		Reason   string `json:"reason"`
		Files    []file `json:"files"`
		NewBytes int64  `json:"new_bytes"`
		MaxBytes int64  `json:"max_bytes"`
	}
	if json.Unmarshal(je.Details, &d) != nil {
		return "", false
	}
	switch d.Reason {
	case "not_source":
		var parts []string
		for _, f := range d.Files[:min(len(d.Files), listed)] {
			parts = append(parts, fmt.Sprintf("%s %s. Arreglo: %s.", f.Path, plain(f.Why), strings.TrimSuffix(f.Fix, ".")))
		}
		if more := len(d.Files) - len(parts); more > 0 {
			parts = append(parts, fmt.Sprintf("Y %d más.", more))
		}
		if len(parts) == 0 {
			return "No entró: solo se versiona código fuente. " + je.Message, true
		}
		return "No entró: solo se versiona código fuente. " + strings.Join(parts, " "), true
	case "secret_held":
		return je.Message, true
	case "ignored_path":
		return "No entró: trae archivos que .gitignore o .jigignore ignoran. " + je.Message, true
	case "land_too_large":
		return fmt.Sprintf("No entró: el cambio trae %s de contenido nuevo y el máximo por cambio es %s. Divídelo o saca lo que no sea código.",
			quota.Size(d.NewBytes), quota.Size(d.MaxBytes)), true
	}
	return "", false
}

// Warnings son los avisos con que entró un cambio. La respuesta de `land` trae objetos (`code`, `message`); su ficha
// (`server_saw.warnings`) solo los textos «código: ruta».
func Warnings(raw json.RawMessage) []string {
	var list []json.RawMessage
	if len(raw) == 0 || json.Unmarshal(raw, &list) != nil {
		return nil
	}
	var out []string
	for _, item := range list {
		var w struct {
			Code    string `json:"code"`
			Message string `json:"message"`
			Next    string `json:"next"`
		}
		var brief string
		if json.Unmarshal(item, &brief) == nil {
			code, path, ok := strings.Cut(brief, ": ")
			switch {
			case ok && code == "doubtful_file":
				w.Code, w.Message = code, path+" parece contenido generado"
			case ok && code == "allowed_path":
				w.Code, w.Message = code, path+" no es código fuente"
			}
		} else if json.Unmarshal(item, &w) != nil {
			continue
		}
		text := plain(w.Message)
		if text == "" {
			continue
		}
		switch w.Code {
		case "allowed_path":
			text += ". Entró por la excepción de [land] allow"
		case "doubtful_file":
			text += ". Si no debe versionarse, añádelo a .jigignore y bórralo"
		default:
			if w.Next != "" {
				text += ". " + w.Next
			}
		}
		out = append(out, strings.TrimSuffix(text, ".")+".")
	}
	return out
}

// Excluded es la nota de una importación sobre lo que jig dejó fuera. Vacía si no dejó nada.
func Excluded(list []jigd.ExcludedFile, count int) string {
	if count == 0 {
		return ""
	}
	var parts []string
	for _, f := range list[:min(len(list), listed)] {
		parts = append(parts, f.Path+" ("+plain(f.Why)+")")
	}
	if more := count - len(parts); more > 0 && len(parts) > 0 {
		parts = append(parts, fmt.Sprintf("y %d más", more))
	}
	s := fmt.Sprintf("Se quedaron fuera %d archivos porque solo se versiona código fuente", count)
	if count == 1 {
		s = "Se quedó fuera 1 archivo porque solo se versiona código fuente"
	}
	if len(parts) == 0 {
		return s + "."
	}
	return s + ": " + strings.Join(parts, ", ") + "."
}
