package issueimport

// GitLab, Gitea y Forgejo escriben lo que se sube a un texto como una ruta sin servidor («/uploads/…», «/attachments/…»),
// que aquí no lleva a nada. Al traer el texto se le pone delante la dirección del origen: las imágenes de lo público se
// vuelven a ver (por el proxy de imágenes) y lo privado queda como enlace para quien tenga cuenta allí. No se descarga nada.

import (
	"regexp"
	"strings"
	"unicode"
)

var (
	// Destino de un enlace o imagen de markdown, o el src/href de una etiqueta.
	gitlabUploadRE  = regexp.MustCompile(`(\]\(|\b(?:src|href)=["'])(/uploads/[0-9a-f]{32}/|/-/project/[0-9]{1,19}/uploads/[0-9a-f]{32}/)`)
	giteaAttachedRE = regexp.MustCompile(`(\]\(|\b(?:src|href)=["'])(/attachments/[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\b)`)
)

// gtAsset es un archivo adjunto a un issue o a un comentario de Gitea. El texto no siempre lo nombra.
type gtAsset struct {
	Name string `json:"name"`
	UUID string `json:"uuid"`
}

var gtUUIDRE = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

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

// Links pone la dirección del proyecto a los archivos subidos que nombra body.
func (p GitLabProject) Links(body string) string {
	return gitlabUploadRE.ReplaceAllStringFunc(body, func(m string) string {
		g := gitlabUploadRE.FindStringSubmatch(m)
		base := p.Server + "/" + p.Path
		if strings.HasPrefix(g[2], "/-/") { // ya dice de qué proyecto es: cuelga del servidor
			base = p.Server
		}
		return g[1] + base + g[2]
	})
}

// Links pone la dirección del servidor a los adjuntos que nombra body.
func (p GiteaProject) Links(body string) string {
	return giteaAttachedRE.ReplaceAllStringFunc(body, func(m string) string {
		g := giteaAttachedRE.FindStringSubmatch(m)
		return g[1] + p.Server + g[2]
	})
}
