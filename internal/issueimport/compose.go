package issueimport

import (
	"context"
	"strconv"
	"strings"
	"unicode"

	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/md"
)

// mdText escapa lo que rompería un texto de enlace en markdown.
func mdText(s string) string {
	r := strings.NewReplacer(`\`, `\\`, "[", `\[`, "]", `\]`, "*", `\*`, "_", `\_`, "`", "\\`", "<", `\<`)
	return r.Replace(s)
}

// webURL deja pasar solo una dirección web que no pueda cerrar el enlace de markdown ni seguir fuera de él: la da el origen, que
// puede ser un servidor cualquiera, y lo que se saliera no iría neutralizado. Con otra cosa devuelve "".
func webURL(s string) string {
	if !strings.HasPrefix(s, "https://") && !strings.HasPrefix(s, "http://") {
		return ""
	}
	if strings.ContainsAny(s, "()<>[]\\`\"") || strings.IndexFunc(s, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) >= 0 {
		return ""
	}
	return s
}

// userLink es `[@login](página de la cuenta en el origen)`. El `@login` va dentro del texto de un enlace, y ahí jighub nunca
// lo trata como mención: no avisa a nadie que se llame igual aquí.
func userLink(o Origin, login string) string {
	login = strings.Join(strings.Fields(login), "") // un salto de línea partiría el enlace y dejaría la mención suelta
	return "[@" + mdText(login) + "](" + o.UserURL(login) + ")"
}

// sourceLink es `[github.com/dueño/repo#12](url)`: la nota al pie de cada issue.
func sourceLink(o Origin, number int, href string) string {
	if href = webURL(href); href == "" {
		href = o.IssueURL(number)
	}
	return "[" + mdText(o.Label) + "#" + strconv.Itoa(number) + "](" + href + ")"
}

func refsNote(o Origin) string {
	return " Los `#N` y `@usuario` del texto original son de " + o.Name + ": aquí no enlazan a nada."
}

// IssueBody arma la descripción del issue importado: el texto original con sus referencias neutralizadas, y una nota al
// pie con el origen. Los asignados que no tienen cuenta con ese nombre en jighub se anotan en la nota.
func IssueBody(o Origin, i Issue, unmatched []string) (string, error) {
	text, _, err := issueBody(o, i, unmatched)
	return text, err
}

// issueBody es IssueBody y dice además si el texto no cabía entero: se recorta él y no la nota.
func issueBody(o Origin, i Issue, unmatched []string) (text string, cut bool, err error) {
	orig := strings.ReplaceAll(i.Body, "\r\n", "\n")
	body, err := md.Neutralize(context.Background(), orig)
	if err != nil {
		return "", false, err // sin neutralizar no se guarda
	}
	var foot strings.Builder
	foot.WriteString("Importado de " + sourceLink(o, i.Number, i.URL))
	if i.Author != "" {
		foot.WriteString(", abierto por " + userLink(o, i.Author))
	}
	foot.WriteString(" en " + o.Name + " el " + i.CreatedAt.UTC().Format("2006-01-02") + ".")
	if body != orig {
		foot.WriteString(refsNote(o))
	}
	if r := i.Reactions.text(); r != "" {
		foot.WriteString(" Reacciones en " + o.Name + " al importar: " + r + ".")
	}
	if len(unmatched) > 0 {
		var l []string
		for _, u := range unmatched {
			l = append(l, userLink(o, u))
		}
		foot.WriteString(" Asignado en " + o.Name + " a " + strings.Join(l, ", ") + ".")
	}
	body = strings.TrimSpace(body)
	if body == "" {
		return "*" + foot.String() + "*", false, nil
	}
	const rule = "\n\n---\n\n*"
	fit := Clip(body, max(0, conv.MaxBody-len(rule)-foot.Len()-1))
	return fit + rule + foot.String() + "*", len(fit) < len(body), nil
}

// CommentBody arma un comentario importado: una línea de procedencia con enlace al original y el texto neutralizado.
func CommentBody(o Origin, c Comment) (string, error) {
	text, _, err := commentBody(o, c)
	return text, err
}

// commentBody es CommentBody y dice además si el texto no cabía entero.
func commentBody(o Origin, c Comment) (text string, cut bool, err error) {
	head := "*Importado de " + o.Name
	if c.Author != "" {
		head = "*Importado de " + userLink(o, c.Author) + " en " + o.Name
	}
	if u := webURL(c.URL); u != "" {
		head += " · [ver el original](" + u + ")"
	}
	head += "*"
	body, err := md.Neutralize(context.Background(), strings.ReplaceAll(c.Body, "\r\n", "\n"))
	if err != nil {
		return "", false, err
	}
	foot := ""
	if r := c.Reactions.text(); r != "" {
		foot = "\n\n*Reacciones en " + o.Name + " al importar: " + r + "*"
	}
	// Se recorta el texto y no el pie: issues.TrimBody cortaría por el final.
	body = strings.TrimSpace(body)
	fit := Clip(body, max(0, conv.MaxBody-len(head)-len(foot)-2))
	return head + "\n\n" + fit + foot, len(fit) < len(body), nil
}

// labelColumns son las etiquetas con las que GitHub, GitLab y Gitea suelen decir en qué va un issue (las listas de sus
// tableros), sin el prefijo de grupo.
var labelColumns = map[string]string{
	"doing": "doing", "in progress": "doing", "in-progress": "doing", "wip": "doing", "en curso": "doing", "en progreso": "doing",
	"in development": "doing",
	"review":         "review", "in review": "review", "in-review": "review", "needs review": "review", "ready for review": "review",
	"code review": "review", "para revisar": "review",
}

// labelColumn es la columna del tablero que dicen las etiquetas («workflow::doing», «status: in review»); con las dos gana
// la revisión. Vacía si ninguna lo dice: el issue entra en «por hacer». Las etiquetas se traen igual.
func labelColumn(labels []issues.ImportLabel) (column string) {
	for _, l := range labels {
		name := strings.ToLower(strings.TrimSpace(l.Name))
		for _, group := range []string{"workflow::", "status::", "state::", "status:", "status/", "state/", "s:"} {
			if rest, ok := strings.CutPrefix(name, group); ok {
				name = strings.TrimSpace(rest)
				break
			}
		}
		if c := labelColumns[name]; c == "review" {
			return c
		} else if c != "" {
			column = c
		}
	}
	return column
}

// Cuts es lo que de un issue no cupo entero: su descripción y cuántos comentarios.
type Cuts struct {
	Body     bool
	Comments int
}

// ToInput convierte un issue de origen (con sus comentarios ya leídos) en lo que guarda issues.Service.Import.
func ToInput(o Origin, i Issue, comments []Comment, matched, unmatched []string, by string) (issues.ImportInput, Cuts, error) {
	var cuts Cuts
	body, cut, err := issueBody(o, i, unmatched)
	if err != nil {
		return issues.ImportInput{}, cuts, err
	}
	cuts.Body = cut
	in := issues.ImportInput{
		Source: o.Source, SourceNumber: i.Number, SourceUpdated: i.UpdatedAt, Title: i.Title,
		Body: body, Open: i.Open, CreatedAt: i.CreatedAt, ClosedAt: i.ClosedAt,
		Assignees: matched, By: by, Author: o.AuthorName(i.Author), Labels: i.Labels, Milestone: i.Milestone, Type: i.Type, Due: i.Due,
		Estimate: i.Estimate, Locked: i.Locked, LockReason: i.LockReason, Column: labelColumn(i.Labels),
	}
	if !in.Open {
		in.Reason = i.Reason
		in.ClosedBy = o.AuthorName(i.ClosedBy)
	}
	for _, c := range comments {
		text, cut, err := commentBody(o, c)
		if err != nil {
			return issues.ImportInput{}, cuts, err
		}
		if cut {
			cuts.Comments++
		}
		in.Comments = append(in.Comments, issues.ImportComment{SourceID: c.ID, Author: o.AuthorName(c.Author), Body: issues.TrimBody(text), CreatedAt: c.CreatedAt})
	}
	return in, cuts, nil
}
