package escritura

// El freno de lo que parece una clave: el mismo para lo que se escribe (`Check`) y para lo que se propone.

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"jighub/internal/idioma"
	"jighub/internal/reglaclaves"
	"jighub/internal/secretos"
	"jighub/internal/textos"
	"jighub/internal/udiff"
)

// byName es lo que se dice de un archivo que solo se sospecha por cómo se llama.
const byName = " (por su nombre)" // idioma: no (se compara; en la web, seenIn)

// looksSecret dice dónde parece haber una clave en un archivo entero, sin su valor; vacío si no lo parece.
func looksSecret(rule reglaclaves.Rule, p string, content []byte) string {
	if rule.AsksContent(p) {
		if len(content) > SecretScanMax {
			if !rule.Confirmed(p) {
				return p + " (" + Unscanned + ")"
			}
		} else if where := KeyIn(rule, p, content); where != "" {
			return where
		}
	}
	if rule.AsksName(p) {
		return p + byName
	}
	return ""
}

// KeyIn dice dónde está la clave escrita dentro de p que hay que frenar; vacío si ninguna. Sabiendo cómo estaba el archivo
// (Rule.Since), solo cuenta la que se añade, como en el editor de la web y en los parches.
func KeyIn(rule reglaclaves.Rule, p string, content []byte) string {
	line, kind := SecretLine(p, content, rule.Except(p))
	if line == 0 {
		return ""
	}
	if old := rule.Old(p); old != nil {
		found := secretos.Nuevos(p, old, content, rule.Except(p))
		if len(found) == 0 {
			return ""
		}
		line, kind = found[0].Linea, found[0].Parece()
	}
	return SecretAt(p, line, kind)
}

// Before lee cómo estaba un archivo en @base, para Rule.Since; nil si no estaba o no se pudo leer (entonces todo es nuevo).
func Before(ctx context.Context, jd History, project string, base uint64) func(string) []byte {
	return func(p string) []byte {
		b, _, err := jd.ReadFile(ctx, project, base, p, SecretScanMax+1)
		if err != nil {
			return nil
		}
		return b
	}
}

// SecretAt es cómo se dice dónde está una clave escrita dentro de un archivo.
func SecretAt(p string, line int, kind string) string { return SecretAtIn(spanish(), p, line, kind) }

// SecretAtIn es SecretAt en el idioma de ctx.
func SecretAtIn(ctx context.Context, p string, line int, kind string) string {
	return textos.RevisionTroncoClaveEnLinea.T(ctx, p, line, kind)
}

// seenIn es lo hallado (looksSecret, en español) en el idioma de ctx.
func seenIn(ctx context.Context, where string) string {
	if idioma.Actual(ctx) == idioma.ES {
		return where
	}
	if p, ok := strings.CutSuffix(where, byName); ok {
		return p + textos.RevisionTroncoClavePorNombre.T(ctx)
	}
	if p, ok := strings.CutSuffix(where, " ("+Unscanned+")"); ok {
		return p + " (" + UnscannedIn(ctx) + ")"
	}
	i := strings.LastIndex(where, ", línea ") // idioma: no (la forma de SecretAt en español)
	if i < 0 {
		return where
	}
	number, kind, ok := strings.Cut(where[i+len(", línea "):], " (parece ") // idioma: no
	line, err := strconv.Atoi(number)
	if !ok || err != nil {
		return where
	}
	return SecretAtIn(ctx, where[:i], line, strings.TrimSuffix(kind, ")"))
}

// Unconfirmable es el rechazo cuando algo de lo hallado no admite confirmación: con [scan] keys = "block", una clave
// escrita dentro de un archivo. paths y seenAt van a la par. nil si todo se puede confirmar.
func Unconfirmable(rule reglaclaves.Rule, paths, seenAt []string) *Refusal {
	no := UnconfirmableIn(spanish(), rule, paths, seenAt)
	if no != nil {
		no.say = func(ctx context.Context) string { return UnconfirmableIn(ctx, rule, paths, seenAt).Msg }
		for i := range no.Problems {
			no.whys = append(no.whys, func(ctx context.Context) string { return UnconfirmableIn(ctx, rule, paths, seenAt).Problems[i].Why })
		}
	}
	return no
}

// UnconfirmableIn es Unconfirmable en el idioma de ctx, para la web.
func UnconfirmableIn(ctx context.Context, rule reglaclaves.Rule, paths, seenAt []string) *Refusal {
	if !rule.Strict() {
		return nil
	}
	var found []string
	var problems []Problem
	for i, where := range seenAt {
		if where == paths[i]+byName || where == paths[i]+" ("+Unscanned+")" {
			continue
		}
		where = seenIn(ctx, where)
		found = append(found, where)
		problems = append(problems, Problem{paths[i], textos.RevisionTroncoClaveDentro.T(ctx, where)})
	}
	if len(found) == 0 {
		return nil
	}
	list := strings.Join(found[:min(len(found), secretsNamed)], "; ")
	if more := len(found) - secretsNamed; more > 0 {
		list += textos.RevisionTroncoClaveYMas.T(ctx, more)
	}
	no := refuse(http.StatusUnprocessableEntity, "refused", "%s",
		textos.RevisionTroncoClaveNoEntra.T(ctx, list, problems[0].Path)+rule.Note())
	no.Problems = problems
	return no
}

// secretsRefusal es la negativa por lo hallado: el rechazo, o lo que falta confirmar.
func secretsRefusal(rule reglaclaves.Rule, paths, seenAt []string) *Refusal {
	if no := Unconfirmable(rule, paths, seenAt); no != nil {
		return no
	}
	return possibleSecret(paths, seenAt)
}

func possibleSecret(paths, seenAt []string) *Refusal {
	no := refuseSaid(http.StatusUnprocessableEntity, "possible_secret", func(ctx context.Context) string { return secretsMessage(ctx, seenAt) })
	no.Paths = paths
	return no
}

// ProposalSecrets es el freno de una propuesta, que llega en archivos enteros o en un parche: nil si no hay nada que confirmar.
// Los nombres que la regla frena los rechaza la propuesta, con su propio porqué. Del parche solo se miran
// las líneas que añade; un parche que no se lee lo rechaza también la propuesta.
func ProposalSecrets(rule reglaclaves.Rule, files []Change, patch string, allow []string) *Refusal {
	var paths, seenAt []string
	rule = rule.Confirm(allow...)
	note := func(p, where string) {
		if where != "" && !slices.Contains(paths, p) {
			paths, seenAt = append(paths, p), append(seenAt, where)
		}
	}
	for _, f := range files {
		if !f.Delete && !rule.Blocks(f.Path) {
			note(f.Path, looksSecret(rule, f.Path, f.Content))
		}
	}
	if patch != "" {
		parsed, err := udiff.ParsePatch(patch)
		if err != nil {
			parsed = nil
		}
		for _, f := range parsed {
			if f.Op == "delete" || rule.Blocks(f.Path) {
				continue
			}
			if rule.AsksContent(f.Path) {
				note(f.Path, addedSecret(f.Path, f.Hunks, rule.Except(f.Path)))
			}
			if f.Op == "add" || f.Op == "rename" {
				if rule.AsksName(f.Path) {
					note(f.Path, f.Path+byName)
				}
			}
		}
	}
	if len(paths) == 0 {
		return nil
	}
	return secretsRefusal(rule, paths, seenAt)
}

// addedSecret busca una clave en las líneas que los tramos añaden, con el número de línea que tendrán. Cada tramo se mira
// entero como queda (contexto y añadido), porque una clave privada ocupa varias líneas, y cuenta lo que toca una añadida.
func addedSecret(p, hunks string, except func(string) bool) string {
	var lines []string
	var added []bool
	first := 0 // la línea, en el archivo que queda, de la primera de lines
	look := func() string {
		if !slices.Contains(added, true) {
			return ""
		}
		for _, h := range secretos.Detectar(p, []byte(strings.Join(lines, "\n")), except) {
			if slices.Contains(added[h.Linea-1:min(h.Hasta, len(added))], true) {
				return SecretAt(p, first+h.Linea-1, h.Parece())
			}
		}
		return ""
	}
	for _, l := range strings.Split(hunks, "\n") {
		switch {
		case strings.HasPrefix(l, "@@"):
			if where := look(); where != "" {
				return where
			}
			lines, added = lines[:0], added[:0]
			// «@@ -a,b +c,d @@»: c es la primera línea del lado nuevo.
			_, after, _ := strings.Cut(l, " +")
			end := strings.IndexAny(after, ", ")
			if end > 0 {
				first, _ = strconv.Atoi(after[:end])
			}
		case strings.HasPrefix(l, "-"), strings.HasPrefix(l, `\`):
		case strings.HasPrefix(l, "+"):
			lines, added = append(lines, l[1:]), append(added, true)
		default:
			lines, added = append(lines, strings.TrimPrefix(l, " ")), append(added, false)
		}
	}
	return look()
}
