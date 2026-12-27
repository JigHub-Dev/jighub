package mcpsrv

// Paquetes en MCP: leer y decir cómo se hace. Publicar lo hace npm o curl desde la máquina del agente, con su token.

import (
	"context"
	"errors"
	"net/url"
	"strings"
)

type packagesRef struct {
	Project string `json:"project,omitempty" jsonschema:"org/proyecto; o di org"`
	Org     string `json:"org,omitempty" jsonschema:"en vez de project: los paquetes de toda la organización que puedes leer"`
	How     bool   `json:"how,omitempty" jsonschema:"true: en vez de la lista, cómo publicar e instalar aquí (permiso, .npmrc, curl y CI)"`
	cursorInput
	textInput
}

type packageRef struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	Format  string `json:"format" jsonschema:"npm, cargo, pypi, oci o generic"`
	Name    string `json:"name" jsonschema:"nombre del paquete, sin la organización"`
	Offset  int    `json:"offset,omitempty" jsonschema:"desde qué versión seguir, si la respuesta anterior dijo que hay más"`
	textInput
}

type pkgSummary struct {
	Name          string `json:"name"`
	Format        string `json:"format"`
	Project       string `json:"project"`
	LatestVersion string `json:"latest_version"`
	KeepVersions  int    `json:"keep_versions"` // 0: todas
}

func (s *session) listPackages(ctx context.Context, in packagesRef) (string, error) {
	org := in.Project == "" && in.Org != ""
	var base, where string
	var err error
	if org {
		base, err = orgPath(in.Org)
		where = in.Org
	} else {
		base, err = projectPath(in.Project)
		where = in.Project
	}
	if err != nil {
		return "", err
	}
	if in.How {
		if org {
			return "", errors.New("con how=true di «project»: se publica en un proyecto")
		}
		return s.packageSetup(ctx, base, in)
	}
	var list page[pkgSummary]
	if err := s.get(ctx, withCursor(base+"/packages?limit=100", in.Cursor), &list); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	t.line("Paquetes de %s: %d", where, len(list.Data))
	t.open()
	for _, p := range list.Data {
		in := ""
		if org {
			in = " en " + where + "/" + p.Project
		}
		t.line("- %s [%s] %s%s", t.inline(p.Name, 160), p.Format, t.inline(p.LatestVersion, 80), in)
	}
	t.close()
	list.more(t)
	t.line("Cómo publicar e instalar aquí: repite con how=true.")
	return t.finish(), nil
}

func (s *session) packageSetup(ctx context.Context, base string, in packagesRef) (string, error) {
	var x struct {
		Permission      string `json:"publish_permission"`
		CanPublish      bool   `json:"can_publish"`
		Blocked         string `json:"publish_blocked"`
		NPMRC           string `json:"npmrc"`
		PackageJSON     string `json:"package_json"`
		NPMPublish      string `json:"npm_publish"`
		NPMInstall      string `json:"npm_install"`
		GenericPublish  string `json:"generic_publish"`
		GenericDownload string `json:"generic_download"`
		CICommand       string `json:"ci_command"`
		CINote          string `json:"ci_note"`
		Limits          string `json:"limits"`
		Formats         []struct {
			Format     string `json:"format"`
			ConfigName string `json:"config_name"`
			Config     string `json:"config"`
			Publish    string `json:"publish"`
			Install    string `json:"install"`
		} `json:"formats"`
	}
	if err := s.get(ctx, base+"/packages/setup", &x); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if x.CanPublish {
		t.line("Publicar pide el permiso %s: este token lo tiene. Ponlo en la variable JIGHUB_TOKEN donde publiques.", x.Permission)
	} else {
		t.line("Publicar pide el permiso %s: con este token no se puede. %s", x.Permission, x.Blocked)
	}
	block := func(title, body string) {
		t.line("%s:", title)
		t.indented(body, 2000)
	}
	block("npm, en .npmrc", x.NPMRC)
	block("npm, en package.json", x.PackageJSON)
	block("npm, publicar e instalar", x.NPMPublish+"\n"+x.NPMInstall)
	block("Archivo suelto, publicar (NOMBRE, VERSION y ARCHIVO son los tuyos)", x.GenericPublish)
	block("Archivo suelto, bajar", x.GenericDownload)
	for _, f := range x.Formats {
		if f.Config != "" {
			block(f.Format+", en "+f.ConfigName, f.Config)
		}
		block(f.Format+", publicar e instalar", f.Publish+"\n"+f.Install)
	}
	block("Desde CI, sin guardar ningún token", x.CICommand)
	t.line("%s", x.CINote)
	t.line("Topes: %s", x.Limits)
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
		return "", errors.New("di el formato (npm, cargo, pypi, oci o generic) y el nombre del paquete")
	}
	var p struct {
		pkgSummary
		Versions []struct {
			Version     string   `json:"version"`
			Tx          uint64   `json:"tx"`
			Tags        []string `json:"tags"`
			RetractedAt string   `json:"retracted_at"`
			TrashedAt   string   `json:"trashed_at"`
			File        string   `json:"file"`
			SHA256      string   `json:"sha256"`
			DownloadURL string   `json:"download_url"`
		} `json:"versions"`
		Install *struct {
			NPMRC      string `json:"npmrc"`
			ConfigName string `json:"config_name"`
			Config     string `json:"config"`
			Command    string `json:"command"`
		} `json:"install"`
	}
	if err := s.get(ctx, base+"/packages/"+url.PathEscape(in.Format)+"/"+url.PathEscape(name), &p); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	t.open() // nombres, versiones y etiquetas los escribió quien publicó
	t.line("%s [%s]", t.inline(p.Name, 160), p.Format)
	if p.KeepVersions > 0 {
		t.line("Conserva %d versiones sin etiqueta: las que sobren al publicar no se borran, van a la papelera (project_trash las restaura; con etiqueta se quedan).", p.KeepVersions)
	}
	from := min(max(in.Offset, 0), len(p.Versions))
	to := min(from+30, len(p.Versions))
	for _, v := range p.Versions[from:to] {
		if v.RetractedAt != "" {
			t.line("- %s (retirada) @%d", t.inline(v.Version, 80), v.Tx)
			continue
		}
		version := v.Version
		if v.TrashedAt != "" {
			version += " (en la papelera)"
		}
		t.line("- %s @%d %s %s sha256:%s %s", t.inline(version, 100), v.Tx, t.inline(strings.Join(v.Tags, ","), 100), t.inline(v.File, 200), v.SHA256, v.DownloadURL)
	}
	if i := p.Install; i != nil {
		if i.NPMRC != "" {
			t.line("En .npmrc:")
			t.indented(i.NPMRC, 500)
		}
		if i.Config != "" {
			t.line("En %s:", i.ConfigName)
			t.indented(i.Config, 500)
		}
		t.line("Para instalar (otra versión: cambia el número):")
		t.indented(i.Command, 1500)
	}
	t.close()
	if to < len(p.Versions) {
		t.line("(%d versiones más: repite con offset=%d)", len(p.Versions)-to, to)
	}
	return t.finish(), nil
}
