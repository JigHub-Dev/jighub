package mcpsrv

// find_files: ir a archivo. Es GET …/files, o GET /api/v1/search/files sin proyecto; qué se puede leer y los topes los decide
// /api/v1.

import (
	"cmp"
	"context"
	"errors"
	"net/url"
	"strconv"
	"strings"
)

type findFilesInput struct {
	Project string `json:"project,omitempty" jsonschema:"org/proyecto; sin él, se mira en todos los que alcanza el token"`
	Query   string `json:"query" jsonschema:"palabras o patrón (*_test.go) de la ruta; ruta:, -ruta:, lenguaje:"`
	After   string `json:"after,omitempty" jsonschema:"para seguir: la última ruta de un listado de solo filtros o, sin project, el next de la respuesta anterior"`
	Ref     any    `json:"ref,omitempty" jsonschema:"@N o marcador (verde, v1.0); sin él, la punta"`
	Trunk   string `json:"trunk,omitempty" jsonschema:"con project: tronco en el que buscar si no es principal"`
	Limit   int    `json:"limit,omitempty" jsonschema:"cuántos como mucho, de 1 a 100 (30 por defecto)"`
	textInput
}

func (s *session) findFiles(ctx context.Context, in findFilesInput) (string, error) {
	query := strings.TrimSpace(in.Query)
	if query == "" {
		return "", errors.New("falta «query», el nombre o parte de la ruta que buscas")
	}
	if strings.TrimSpace(in.Project) == "" {
		return s.findFilesEverywhere(ctx, query, in)
	}
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	q := url.Values{"q": {query}}
	ref, err := refArg(in.Ref)
	if err != nil {
		return "", err
	}
	switch {
	case in.Trunk != "" && in.Trunk != "principal":
		q.Set("ref", in.Trunk+"@"+cmp.Or(ref, "tip"))
	case ref != "":
		q.Set("ref", ref)
	}
	if in.After != "" {
		q.Set("after", in.After)
	}
	if in.Limit != 0 {
		q.Set("limit", strconv.Itoa(in.Limit))
	}
	var d struct {
		Tx    uint64 `json:"tx"`
		Trunk string `json:"trunk"`
		Total int    `json:"total"`
		Next  string `json:"next"`
		Files []struct {
			Path   string `json:"path"`
			Size   int64  `json:"size"`
			LastTx uint64 `json:"last_tx"`
		} `json:"files"`
	}
	if err := s.get(ctx, base+"/files?"+q.Encode(), &d); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if d.Total == 0 {
		t.line("En %s@%d ningún archivo cumple esa búsqueda.", t.inline(d.Trunk, 100), d.Tx)
		return t.finish(), nil
	}
	t.line("En %s@%d, %d archivo(s) cumplen.", t.inline(d.Trunk, 100), d.Tx, d.Total)
	t.open()
	for _, f := range d.Files {
		t.line("%s  (%d bytes, cambiado en @%d)", t.path(f.Path), f.Size, f.LastTx)
	}
	t.close()
	switch {
	case d.Next != "":
		t.line("Quedan más: repite con after igual a la última ruta de la lista.")
	case d.Total > len(d.Files) && in.After == "":
		t.line("Se ven los %d más probables: acota con más palabras o con ruta:.", len(d.Files))
	}
	return t.finish(), nil
}

func (s *session) findFilesEverywhere(ctx context.Context, query string, in findFilesInput) (string, error) {
	ref, err := refArg(in.Ref)
	if err != nil {
		return "", err
	}
	if ref != "" || in.Limit != 0 || in.Trunk != "" {
		return "", errors.New("«ref», «trunk» y «limit» solo valen con «project»")
	}
	q := url.Values{"q": {query}}
	if in.After != "" {
		q.Set("after", in.After)
	}
	var d struct {
		Projects []struct {
			Org     string `json:"org"`
			Project string `json:"project"`
			Tx      uint64 `json:"tx"`
			Total   int    `json:"total"`
			Files   []struct {
				Path string `json:"path"`
			} `json:"files"`
		} `json:"projects"`
		Unsearched []struct {
			Org     string `json:"org"`
			Project string `json:"project"`
		} `json:"unsearched"`
		Searched int    `json:"searched"`
		Next     string `json:"next"`
	}
	if err := s.get(ctx, "/api/v1/search/files?"+q.Encode(), &d); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	t.line("Se miraron %d proyecto(s); %d con archivos que cumplen.", d.Searched, len(d.Projects))
	t.open()
	for _, p := range d.Projects {
		t.line("%s/%s (@%d), %d archivo(s):", t.path(p.Org), t.path(p.Project), p.Tx, p.Total)
		for _, f := range p.Files {
			t.line("  %s", t.path(f.Path))
		}
	}
	for _, x := range d.Unsearched {
		t.line("Sin mirar: %s/%s", t.path(x.Org), t.path(x.Project))
	}
	t.close()
	if d.Next != "" {
		t.line("Quedan proyectos: repite con after=%s.", t.path(d.Next))
	}
	return t.finish(), nil
}
