// Package filtro dice con palabras lo que jig no deja entrar en el tronco (solo entra código fuente, y con tope de tamaño) y lo
// que deja entrar con aviso (docs/PROTOCOLO.md de jig, «Solo entra código fuente»). jighub no filtra nada por su cuenta: traduce
// lo que contesta jig.
package filtro

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/quota"
	"jighub/internal/textos"
)

// listed es cuántos archivos se nombran en un mensaje.
const listed = 3

// File es un archivo que jig no deja entrar: por qué y cómo se arregla. Bytes y MaxBytes solo van si es por grande.
type File struct {
	Path     string `json:"path"`
	Why      string `json:"why"`
	Fix      string `json:"fix"`
	Bytes    int64  `json:"bytes"`
	MaxBytes int64  `json:"max_bytes"`
}

// Reason es el porqué, con los tamaños como los lee una persona. Lo demás es la frase de jig, tal cual.
func (f File) Reason(ctx context.Context) string {
	size, limit, big := f.Bytes, f.MaxBytes, f.MaxBytes > 0
	if !big {
		size, limit, big = jigd.Sizes313(f.Why)
	}
	if !big {
		return f.Why
	}
	return textos.IssuesEArchivoPesa.T(ctx, sized(ctx, size), sized(ctx, limit))
}

// sized es un tamaño con la coma o el punto decimal del idioma de ctx.
func sized(ctx context.Context, n int64) string {
	if idioma.Actual(ctx) == idioma.ES {
		return quota.Size(n)
	}
	return strings.Replace(quota.Size(n), ",", ".", 1)
}

// Refusal es el texto para la persona de un rechazo del filtro, del tope por cambio o de la falta de espacio. Falso: el error
// es de otra cosa.
func Refusal(err error) (string, bool) { return RefusalIn(textos.IssuesEEspanol(), err) }

// RefusalIn es Refusal en el idioma de ctx. Lo que escribe jig sale como lo manda.
func RefusalIn(ctx context.Context, err error) (string, bool) {
	var je *jigd.Error
	if !errors.As(err, &je) {
		return "", false
	}
	if errors.Is(je, authz.ErrDiskFull) { // el disco del servidor, no el tope del proyecto
		return textos.OrgCDiscoLleno.T(ctx), true
	}
	if jigd.TooManyProjects(err) {
		return textos.IssuesEProyectosTope.T(ctx), true
	}
	if je.Code == "QuotaExceeded" {
		return textos.IssuesESinEspacio.T(ctx), true
	}
	var d struct {
		Reason   string `json:"reason"`
		Files    []File `json:"files"`
		NewBytes int64  `json:"new_bytes"`
		MaxBytes int64  `json:"max_bytes"`
	}
	if json.Unmarshal(je.Details, &d) != nil {
		return "", false
	}
	switch d.Reason {
	case "scan":
		return scanRefusal(ctx, Findings(err)), true
	case "not_source":
		var parts []string
		for _, f := range d.Files[:min(len(d.Files), listed)] {
			parts = append(parts, textos.IssuesEArreglo.T(ctx, f.Path, f.Reason(ctx), strings.TrimSuffix(f.Fix, ".")))
		}
		if more := len(d.Files) - len(parts); more > 0 {
			parts = append(parts, textos.IssuesEYArchivosMas.T(ctx, more))
		}
		if len(parts) == 0 {
			return textos.IssuesESoloCodigo.T(ctx, je.Message), true
		}
		return textos.IssuesESoloCodigo.T(ctx, strings.Join(parts, " ")), true
	case "secret_held":
		return je.Message, true
	case "ignored_path":
		return textos.IssuesEIgnorados.T(ctx, je.Message), true
	case "land_too_large":
		return textos.IssuesECambioGrande.T(ctx, sized(ctx, d.NewBytes), sized(ctx, d.MaxBytes)), true
	}
	return "", false
}

// Warnings son los avisos con que entró un cambio. La respuesta de `land` trae objetos (`code`, `message`); su ficha
// (`server_saw.warnings`) solo los textos «código: ruta».
func Warnings(raw json.RawMessage) []string { return WarningsIn(textos.IssuesEEspanol(), raw) }

// WarningsIn es Warnings en el idioma de ctx.
func WarningsIn(ctx context.Context, raw json.RawMessage) []string {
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
			Path    string `json:"path"`
			Field   string `json:"field"`
			Type    string `json:"type"`
			Line    int    `json:"line"`
		}
		var brief string
		if json.Unmarshal(item, &brief) == nil {
			code, path, ok := strings.Cut(brief, ": ")
			switch {
			case ok && code == "doubtful_file":
				w.Code, w.Message = code, textos.IssuesEPareceGenerado.T(ctx, path)
			case ok && code == "allowed_path":
				w.Code, w.Message = code, textos.IssuesENoEsCodigo.T(ctx, path)
			case ok && (code == "public_secret" || code == "scan_warn"):
				w.Code, w.Path = code, path
				if field, text := strings.CutPrefix(path, "campo:"); text {
					w.Path, w.Field = "", field
				}
			}
		} else if json.Unmarshal(item, &w) != nil {
			continue
		}
		if text, ok := scanWarning(ctx, w.Code, w.Path, w.Field, w.Type, w.Line); ok {
			out = append(out, text+".")
			continue
		}
		text := w.Message
		if text == "" {
			continue
		}
		switch w.Code {
		case "allowed_path":
			text = textos.IssuesEPorExcepcion.T(ctx, text)
		case "doubtful_file":
			text = textos.IssuesENoVersionar.T(ctx, text)
		default:
			if w.Next != "" {
				text += ". " + w.Next
			}
		}
		out = append(out, strings.TrimSuffix(text, ".")+".")
	}
	return out
}
