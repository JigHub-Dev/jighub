package filtro

// Lo que dicen las reglas `[scan]` de jig.toml (contrato de jig 309): los rechazos de una regla en `block` y los avisos
// `public_secret` y `scan_warn`. El texto se arma solo con la ruta, la línea y la clase, nunca con el mensaje de jig: así
// no puede salir el valor de una clave.

import (
	"context"
	"encoding/json"
	"errors"
	"path"
	"slices"
	"strconv"
	"strings"

	"jighub/internal/jigd"
	"jighub/internal/textos"
)

// Finding es algo que una regla `[scan]` en `block` encontró: la ruta (vacía si fue en un texto) y qué y dónde.
type Finding struct {
	Path, Why string
	excusable bool // se puede declarar en [[scan.allow]]: es de un archivo y no de la lista personal

	// Con lo que se arma Why, para decirlo en otro idioma.
	class, field string
	line         int
}

// WhyIn es Why en el idioma de ctx.
func (f Finding) WhyIn(ctx context.Context) string {
	why := kind(ctx, f.class)
	switch {
	case f.Path == "" && f.field != "":
		why = textos.IssuesEEnElTexto.T(ctx, why, f.field)
		if f.line > 0 {
			why = textos.IssuesEComaLinea.T(ctx, why, f.line)
		}
	case f.line > 0:
		why = textos.IssuesEEnLaLinea.T(ctx, why, f.line)
	}
	return why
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
		found := Finding{Path: f.Path, excusable: f.Path != "" && f.Type != "private", class: f.Type, field: f.Field, line: f.Line}
		found.Why = found.WhyIn(textos.IssuesEEspanol())
		out = append(out, found)
	}
	return out
}

func scanRefusal(ctx context.Context, found []Finding) string {
	var parts []string
	for _, f := range found[:min(len(found), listed)] {
		if f.Path == "" {
			parts = append(parts, f.WhyIn(ctx))
			continue
		}
		parts = append(parts, f.Path+": "+f.WhyIn(ctx))
	}
	if more := len(found) - len(parts); more > 0 {
		parts = append(parts, textos.IssuesEScanMas.T(ctx, more))
	}
	msg := textos.IssuesEScanFrena.T(ctx)
	if len(parts) > 0 {
		msg += ": " + strings.Join(parts, "; ")
	}
	switch {
	case len(found) == 0 || slices.ContainsFunc(found, func(f Finding) bool { return f.excusable }):
		return textos.IssuesEScanDeclara.T(ctx, msg)
	case !slices.ContainsFunc(found, func(f Finding) bool { return f.Path != "" }):
		return textos.IssuesEScanDelTexto.T(ctx, msg)
	}
	return textos.IssuesEScanRepite.T(ctx, msg)
}

// kind es la clase de un hallazgo como la lee una persona; la de un patrón propio es su nombre.
func kind(ctx context.Context, t string) string {
	switch t {
	case "env":
		return ".env"
	case "key", "keys":
		return textos.IssuesEClaseClave.T(ctx)
	case "email":
		return textos.IssuesEClaseCorreo.T(ctx)
	case "ip":
		return textos.IssuesEClaseIP.T(ctx)
	case "home":
		return textos.IssuesEClaseCuenta.T(ctx)
	case "people":
		return textos.IssuesEClasePersona.T(ctx)
	case "private": // de la lista de la persona: ni la palabra ni la lista llegan aquí
		return textos.IssuesEClasePrivada.T(ctx)
	case "out":
		return textos.IssuesEClaseRuta.T(ctx)
	case "":
		return textos.IssuesEClaseDato.T(ctx)
	}
	return t
}

// scanWarning es el texto de un aviso `public_secret` o `scan_warn`; falso si code es otro.
func scanWarning(ctx context.Context, code, file, field, class string, line int) (string, bool) {
	where := file
	switch {
	case where == "" && field != "":
		where = textos.IssuesETextoCampo.T(ctx, field)
		if line > 0 {
			where = textos.IssuesEComaLinea.T(ctx, where, line)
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
		return textos.IssuesEClavePublica.T(ctx, where, kind(ctx, class)), true
	case "scan_warn":
		found, next := textos.IssuesEScanWarn.T(ctx), textos.IssuesEQuitaloDeclara.T(ctx)
		if class != "" {
			found = textos.IssuesEScanWarnClase.T(ctx, kind(ctx, class))
		}
		switch {
		case class == "private":
			found, next = textos.IssuesEClasePrivada.T(ctx), textos.IssuesEQuitala.T(ctx)
		case file == "" && field != "":
			next = textos.IssuesENoEscribas.T(ctx)
		}
		return where + ": " + found + ". " + next, true
	}
	return "", false
}
