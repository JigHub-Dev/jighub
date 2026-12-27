package issueimport

import (
	"context"
	"net/url"
	"regexp"
	"strings"
)

// glBotRE es el usuario de un token de proyecto o de grupo: no es la persona que lo pegó.
var glBotRE = regexp.MustCompile(`^(project|group)_[0-9]+_bot`)

// Viewer es el usuario del token; "" si el token no es de una persona.
func (g *GitLab) Viewer(ctx context.Context) (string, error) {
	var u struct {
		Username string `json:"username"`
		Bot      bool   `json:"bot"`
	}
	if _, err := g.get(ctx, g.Base+"/user", &u); err != nil {
		return "", err
	}
	if u.Bot || glBotRE.MatchString(u.Username) {
		return "", nil
	}
	return u.Username, nil
}

// Viewer es el usuario del token.
func (g *Gitea) Viewer(ctx context.Context) (string, error) {
	var u struct {
		Login string `json:"login"`
	}
	if _, err := g.get(ctx, g.Base+"/user", &u); err != nil {
		return "", err
	}
	return u.Login, nil
}

// Viewer es el identificador del usuario del token; "" si el token no es de una persona (los de acceso de un repositorio).
func (b *Bitbucket) Viewer(ctx context.Context) (string, error) {
	var u struct {
		UUID string `json:"uuid"`
		Type string `json:"type"`
	}
	if _, err := b.get(ctx, b.Base+"/user", &u); err != nil {
		return "", err
	}
	if u.Type != "user" {
		return "", nil
	}
	return u.UUID, nil
}

// GetJSON lee una dirección de la API del repositorio (`rest` empieza por «/»).
func (b *Bitbucket) GetJSON(ctx context.Context, rest string, q url.Values, out any) error {
	_, err := b.get(ctx, b.repoURL(rest, q), out)
	return err
}

// File es el contenido de un archivo en un commit. path ya viene sin tramos «.» ni «..».
func (b *Bitbucket) File(ctx context.Context, commit, path string) ([]byte, error) {
	_, body, err := b.fetch(ctx, b.repoURL(SrcPath(commit, path), nil))
	return body, err
}

// SrcPath es la ruta de la API de un archivo en un commit, con cada tramo escapado.
func SrcPath(commit, path string) string {
	parts := strings.Split(path, "/")
	for i := range parts {
		parts[i] = url.PathEscape(parts[i])
	}
	return "/src/" + url.PathEscape(commit) + "/" + strings.Join(parts, "/")
}
