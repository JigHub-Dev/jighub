package mcpsrv

// Paquetes en MCP: solo lectura. Publicar lo hace npm o curl desde la máquina del agente, con su token.

import (
	"context"
	"errors"
	"net/url"
	"strings"
)

type packagesRef struct {
	Project string `json:"project" jsonschema:"organización/proyecto"`
	textInput
}

type packageRef struct {
	Project string `json:"project" jsonschema:"organización/proyecto"`
	Format  string `json:"format" jsonschema:"npm o generic"`
	Name    string `json:"name" jsonschema:"nombre del paquete, sin la organización"`
	textInput
}

type pkgSummary struct {
	Name          string `json:"name"`
	Format        string `json:"format"`
	LatestVersion string `json:"latest_version"`
}

func (s *session) listPackages(ctx context.Context, in packagesRef) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	var list page[pkgSummary]
	if err := s.get(ctx, base+"/packages?limit=100", &list); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	t.line("Paquetes de %s: %d", in.Project, len(list.Data))
	t.open()
	for _, p := range list.Data {
		t.line("- %s [%s] %s", t.inline(p.Name, 160), p.Format, t.inline(p.LatestVersion, 80))
	}
	t.close()
	list.more(t)
	return t.finish(), nil
}

func (s *session) getPackage(ctx context.Context, in packageRef) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	name := in.Name
	if _, short, ok := strings.Cut(name, "/"); ok {
		name = short
	}
	if name == "" || in.Format == "" || strings.Contains(name+in.Format, "..") {
		return "", errors.New("di el formato (npm o generic) y el nombre del paquete")
	}
	var p struct {
		pkgSummary
		Versions []struct {
			Version     string   `json:"version"`
			Tx          uint64   `json:"tx"`
			Tags        []string `json:"tags"`
			RetractedAt string   `json:"retracted_at"`
			File        string   `json:"file"`
			SHA256      string   `json:"sha256"`
			DownloadURL string   `json:"download_url"`
		} `json:"versions"`
	}
	if err := s.get(ctx, base+"/packages/"+url.PathEscape(in.Format)+"/"+url.PathEscape(name), &p); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	t.open() // nombres, versiones y etiquetas los escribió quien publicó
	t.line("%s [%s]", t.inline(p.Name, 160), p.Format)
	for i, v := range p.Versions {
		if i == 30 {
			t.line("(%d versiones más en la web)", len(p.Versions)-i)
			break
		}
		if v.RetractedAt != "" {
			t.line("- %s (retirada) @%d", t.inline(v.Version, 80), v.Tx)
			continue
		}
		t.line("- %s @%d %s %s sha256:%s %s", t.inline(v.Version, 80), v.Tx, t.inline(strings.Join(v.Tags, ","), 100), t.inline(v.File, 200), v.SHA256, v.DownloadURL)
	}
	t.close()
	return t.finish(), nil
}
