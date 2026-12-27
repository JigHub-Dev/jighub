package mcpsrv

// Crear, publicar y rehacer versiones desde MCP. Todo lo decide /api/v1.

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type releaseCreateInput struct {
	Project    string `json:"project" jsonschema:"org/proyecto"`
	Tag        string `json:"tag" jsonschema:"etiqueta nueva, por ejemplo v1.0"`
	Title      string `json:"title,omitempty" jsonschema:"título"`
	Notes      string `json:"notes,omitempty" jsonschema:"notas en markdown; un borrador sin ellas las trae escritas"`
	Change     uint64 `json:"change,omitempty" jsonschema:"el @N de la versión; sin él, la punta del tronco"`
	Trunk      string `json:"trunk,omitempty" jsonschema:"el tronco de una versión del que sale (v1 para un v1.0.1); sin él, principal. change es de ese tronco"`
	Latest     bool   `json:"latest,omitempty" jsonschema:"true: fijarla como la última aunque haya una con un número mayor; pide publish. Solo si te lo pidieron"`
	Prerelease bool   `json:"prerelease,omitempty" jsonschema:"true: es preliminar"`
	Publish    bool   `json:"publish,omitempty" jsonschema:"true: publicada de una vez, sin pasar por borrador"`
	idemInput
}

type releaseWritten struct {
	Tag   string `json:"tag"`
	State string `json:"state"`
	Tx    uint64 `json:"tx"`
	Trunk string `json:"trunk"`
	URL   string `json:"url"`
}

func (v releaseWritten) String() string {
	state := "publicada"
	if v.State == "draft" {
		state = "borrador"
	}
	return fmt.Sprintf("versión %s (%s) en %s: %s", v.Tag, state, versionAt(v.Trunk, v.Tx), v.URL)
}

type releaseFileInput struct {
	Project       string `json:"project" jsonschema:"org/proyecto"`
	Tag           string `json:"tag" jsonschema:"etiqueta de la versión, borrador o publicada"`
	Name          string `json:"name" jsonschema:"nombre con el que se baja, sin carpetas"`
	Content       string `json:"content,omitempty" jsonschema:"el archivo, si es texto"`
	ContentBase64 string `json:"content_base64,omitempty" jsonschema:"el archivo en base64, si es binario"`
	Replace       bool   `json:"replace,omitempty" jsonschema:"true: sustituye el archivo que ya tenga ese nombre. Solo si te lo pidieron"`
}

// versionAt escribe el @N de una versión: `@12` en principal y `v1@3` en el tronco de una versión.
func versionAt(trunk string, tx uint64) string {
	if trunk == "" || trunk == "principal" {
		return fmt.Sprintf("@%d", tx)
	}
	return fmt.Sprintf("%s@%d", trunk, tx)
}

func registerReleaseWriting(srv *mcp.Server, s *session) {
	registerMarkers(srv, s) // marcadores.go
	registerTrunks(srv, s)  // troncos.go
	registerShipped(srv, s) // donde.go
	addCreate(srv, "create_release", "Crear una versión", "Crea una versión en borrador o, con publish, ya publicada (crea su marcador fijo y avisa a quien la sigue: publícala solo si te lo pidieron). Pide project.land.", s.createRelease)
	add(srv, "publish_release", "Publicar un borrador de versión", "Publica un borrador y avisa a los seguidores; close_milestone cierra su hito (mira antes readiness). Solo si te lo pidieron. Pide project.land.", false, s.publishRelease)
	add(srv, "upload_release_file", "Adjuntar un archivo a una versión", "Sube un archivo a una versión (content si es texto, content_base64 si es binario), hasta unos 9 MB; uno mayor, «jh version subir». Sin replace no pisa uno con el mismo nombre; lo que sustituye un agente va a project_trash. Pide project.land.", false, s.uploadReleaseFile)
	add(srv, "rebuild_release", "Rehacer los archivos de una versión", "Vuelve a preparar los tar.gz y zip de una versión publicada que fallaron o se perdieron. Pide project.land.", false, s.rebuildRelease)
}

func (s *session) createRelease(ctx context.Context, in releaseCreateInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	var v releaseWritten
	if err := s.post(ctx, base+"/releases", map[string]any{"tag": in.Tag, "title": in.Title, "notes": in.Notes, "tx": in.Change, "trunk": in.Trunk, "prerelease": in.Prerelease, "publish": in.Publish, "latest": in.Latest}, &v); err != nil {
		return "", err
	}
	how := "update_release con tag=" + oneLine(v.Tag, 100) + " y delete=true borra el borrador"
	if v.State != "draft" {
		how = "update_release con tag=" + oneLine(v.Tag, 100) + " y withdraw=<motivo> la retira"
	}
	return "Creada la " + v.String() + s.deshacer(how), nil
}

func (s *session) rebuildRelease(ctx context.Context, in releaseTalkInput) (string, error) {
	return s.releaseStep(ctx, in, "rebuild", "Preparando los archivos de la ")
}

func (s *session) releaseStep(ctx context.Context, in releaseTalkInput, step, said string) (string, error) {
	path, err := releasePath(in.Project, in.Tag)
	if err != nil {
		return "", err
	}
	var v releaseWritten
	if err := s.post(ctx, path+"/"+step, nil, &v); err != nil {
		return "", err
	}
	return said + v.String(), nil
}

func (s *session) uploadReleaseFile(ctx context.Context, in releaseFileInput) (string, error) {
	path, err := releasePath(in.Project, in.Tag)
	if err != nil {
		return "", err
	}
	name := strings.TrimSpace(in.Name)
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `/\`) {
		return "", errors.New("«name» es el nombre del archivo, sin carpetas")
	}
	if (in.Content == "") == (in.ContentBase64 == "") {
		return "", errors.New("manda content (texto) o content_base64 (binario), uno de los dos")
	}
	data := []byte(in.Content)
	if in.ContentBase64 != "" {
		if data, err = base64.StdEncoding.DecodeString(in.ContentBase64); err != nil || len(data) == 0 {
			return "", errors.New("«content_base64» es el archivo en base64 estándar, sin el prefijo data:")
		}
	}
	path += "/assets/" + url.PathEscape(name)
	if in.Replace {
		path += "?replace=true"
	}
	var a struct {
		Name   string `json:"name"`
		Size   int64  `json:"size"`
		SHA256 string `json:"sha256"`
	}
	if err := s.call(ctx, http.MethodPost, path, rawBody{kind: "application/octet-stream", data: data}, &a); err != nil {
		return "", err
	}
	// El nombre que guardó el servidor lo eligió quien llama: en una línea.
	t := &text{}
	t.line(s.dice("Subido %s a la versión %s de %s: %d B, sha256:%s."), t.inline(a.Name, 200), in.Tag, in.Project, a.Size, t.inline(a.SHA256, 64))
	t.line(s.dice("Para deshacerlo: update_release con tag=%s y remove_asset=%s lo quita."), t.inline(in.Tag, 100), t.inline(a.Name, 200))
	return t.finish(), nil
}
