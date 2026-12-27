package issueimport

// GitLab, Gitea y Forgejo escriben lo que se sube a un texto como una ruta sin servidor («/uploads/…», «/attachments/…»),
// que aquí no lleva a nada. Al traer el texto se le pone delante la dirección del origen: las imágenes de lo público se
// vuelven a ver (por el proxy de imágenes) y lo privado queda como enlace para quien tenga cuenta allí. No se descarga nada.

import (
	"encoding/json"
	"regexp"
	"strings"
	"unicode"
)

var (
	// Destino de un enlace o imagen de markdown, o el src/href de una etiqueta.
	gitlabUploadRE  = regexp.MustCompile(`(\]\(|\b(?:src|href)=["'])(/uploads/[0-9a-f]{32}/|/-/project/[0-9]{1,19}/uploads/[0-9a-f]{32}/)`)
	giteaAttachedRE = regexp.MustCompile(`(\]\(|\b(?:src|href)=["'])(/?attachments/[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\b)`)
	// Lo que solo entiende GitLab y aquí se leería como texto: las medidas tras una imagen («{width=600}») y los emoji con
	// nombre propio o con tono de piel.
	gitlabSizeRE  = regexp.MustCompile(`(!\[[^\]\n]*\]\((?:[^()\n]|\([^()\n]*\))*\))\{(?:[ ,]*(?:width|height)=(?:"[0-9]{1,5}(?:px|%)?"|[0-9]{1,5}(?:px|%)?))+ *\}`)
	gitlabEmojiRE = regexp.MustCompile(`:(?:slight_smile|(thumbsup|thumbsdown|clap|pray|muscle|point_right|handshake|shrug)_tone[1-5]):`)
)

// gtAsset es un archivo adjunto a un issue o a un comentario de Gitea. El texto no siempre lo nombra.
type gtAsset struct {
	Name string `json:"name"`
	UUID string `json:"uuid"`
}

var gtUUIDRE = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// WithAttachments es body con los adjuntos que no nombra, de la lista «assets» tal como la da Gitea en un comentario.
func (p GiteaProject) WithAttachments(body string, assets json.RawMessage) string {
	var files []gtAsset
	if len(assets) == 0 || json.Unmarshal(assets, &files) != nil {
		return body
	}
	return p.attached(body, files[:min(len(files), maxNested)])
}

// attached añade al final de body los adjuntos que no nombra, con la dirección armada aquí: la que diga el origen no se usa.
func (p GiteaProject) attached(body string, files []gtAsset) string {
	var list strings.Builder
	for _, f := range files {
		if p.Server == "" || !gtUUIDRE.MatchString(f.UUID) || strings.Contains(body, f.UUID) {
			continue
		}
		name := strings.Map(func(c rune) rune {
			if !unicode.IsPrint(c) || strings.ContainsRune("[]()<>`\\", c) {
				return -1
			}
			return c
		}, Clip(f.Name, 200))
		if name == "" {
			name = "archivo"
		}
		list.WriteString("\n- [" + name + "](" + p.Server + "/attachments/" + f.UUID + ")")
	}
	if list.Len() == 0 {
		return body
	}
	return strings.TrimSpace(body + "\n\n**Adjuntos en el origen**\n" + list.String())
}

// Links deja body listo para leerse fuera de GitLab: la dirección del proyecto en los archivos subidos que nombra, y en
// markdown corriente lo que solo GitLab entiende.
func (p GitLabProject) Links(body string) string {
	body = gitlabQuotes(body)
	if strings.Contains(body, "){") || strings.Contains(body, ":slight_smile:") || strings.Contains(body, "_tone") {
		body = outsideCode(body, func(prose string) string {
			prose = gitlabSizeRE.ReplaceAllString(prose, "$1")
			return gitlabEmojiRE.ReplaceAllStringFunc(prose, func(m string) string {
				if base := gitlabEmojiRE.FindStringSubmatch(m)[1]; base != "" {
					return ":" + base + ":"
				}
				return ":slightly_smiling_face:"
			})
		})
	}
	return gitlabUploadRE.ReplaceAllStringFunc(body, func(m string) string {
		g := gitlabUploadRE.FindStringSubmatch(m)
		base := p.Server + "/" + p.Path
		if strings.HasPrefix(g[2], "/-/") { // ya dice de qué proyecto es: cuelga del servidor
			base = p.Server
		}
		return g[1] + base + g[2]
	})
}

// gitlabQuotes convierte la cita de varias líneas de GitLab (un «>>>» antes y otro después) en una de markdown: sin esto
// lo citado se lee como dicho por quien escribe.
func gitlabQuotes(body string) string {
	if !strings.Contains(body, ">>>") {
		return body
	}
	lines := strings.Split(body, "\n")
	fence, open := "", -1
	for i, line := range lines {
		mark := strings.TrimSpace(line)
		switch {
		case fence != "":
			if strings.HasPrefix(mark, fence) {
				fence = ""
			}
		case strings.HasPrefix(mark, "```") || strings.HasPrefix(mark, "~~~"):
			fence = mark[:3]
		case mark != ">>>":
		case open < 0:
			open = i
		default:
			for j := open + 1; j < i; j++ {
				lines[j] = strings.TrimRight("> "+lines[j], " \r")
			}
			lines[open], lines[i], open = "", "", -1
		}
	}
	return strings.Join(lines, "\n")
}

// Links pone la dirección del servidor a los adjuntos que nombra body, que Gitea escribe con «/» delante o sin ella.
func (p GiteaProject) Links(body string) string {
	return giteaAttachedRE.ReplaceAllStringFunc(body, func(m string) string {
		g := giteaAttachedRE.FindStringSubmatch(m)
		return g[1] + p.Server + "/" + strings.TrimPrefix(g[2], "/")
	})
}
