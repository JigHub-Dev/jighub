package lockfile

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strings"
)

// pom.xml y gradle.lockfile.
//
// Del pom salen solo las dependencias declaradas en el propio archivo, con versión literal o resuelta con sus propiedades
// y su dependencyManagement: no se leen padres, BOM ni repositorios, y no hay transitivas. Los perfiles se ignoran.

const (
	maxXMLDepth   = 64
	maxXMLName    = 200
	maxXMLText    = 1024
	maxProperties = 5000
	maxExpanded   = 256
)

type mavenDep struct{ group, artifact, version, scope string }

func (d *mavenDep) set(field, value string) {
	switch field {
	case "groupId":
		d.group = value
	case "artifactId":
		d.artifact = value
	case "version":
		d.version = value
	case "scope":
		d.scope = value
	}
}

// xmlCharset admite las codificaciones de un byte que aún declaran algunos pom; no hay más entidades ni fuentes externas.
func xmlCharset(charset string, r io.Reader) (io.Reader, error) {
	switch strings.ToLower(charset) {
	case "iso-8859-1", "latin1", "us-ascii", "windows-1252":
	default:
		return nil, fmt.Errorf("codificación %.40q no soportada", charset) // idioma: no
	}
	raw, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	out := make([]rune, len(raw))
	for i, c := range raw {
		out[i] = rune(c)
	}
	return strings.NewReader(string(out)), nil
}

// expand sustituye ${propiedad}. El tope de longitud corta las propiedades que se multiplican entre sí.
func expand(s string, props map[string]string) (string, bool) {
	for range 10 {
		i := strings.Index(s, "${")
		if i < 0 {
			return s, true
		}
		var sb strings.Builder
		for i >= 0 {
			j := strings.IndexByte(s[i:], '}')
			if j < 0 {
				return "", false
			}
			v, ok := props[s[i+2:i+j]]
			if !ok {
				return "", false
			}
			sb.WriteString(s[:i])
			sb.WriteString(v)
			s = s[i+j+1:]
			if sb.Len() > maxExpanded {
				return "", false
			}
			i = strings.Index(s, "${")
		}
		sb.WriteString(s)
		if s = sb.String(); len(s) > maxExpanded {
			return "", false
		}
	}
	return "", false
}

// mavenVersion acepta una versión literal o la fijada "[1.0]"; los rangos y LATEST/RELEASE no dicen qué se usa.
func mavenVersion(v string) string {
	if inner, ok := strings.CutPrefix(v, "["); ok {
		if inner, ok = strings.CutSuffix(inner, "]"); ok {
			v = inner
		}
	}
	if strings.ContainsAny(v, "[](),$") || v == "LATEST" || v == "RELEASE" {
		return ""
	}
	return v
}

func parsePOM(ctx context.Context, b *builder, data []byte) error {
	dec := xml.NewDecoder(bytes.NewReader(data))
	dec.CharsetReader = xmlCharset
	var (
		stack         []string
		text          strings.Builder
		long          bool
		props         = map[string]string{}
		project       = map[string]string{}
		parent        = map[string]string{}
		deps, managed []mavenDep
		cur           mavenDep
	)
	// under dice si la pila es exactamente path, o path más un elemento.
	under := func(extra int, path ...string) bool {
		if len(stack) != len(path)+extra {
			return false
		}
		for i, name := range path {
			if stack[i] != name {
				return false
			}
		}
		return true
	}
	direct := []string{"project", "dependencies", "dependency"}
	management := []string{"project", "dependencyManagement", "dependencies", "dependency"}
	for n := 0; ; n++ {
		if n%1024 == 0 && ctx.Err() != nil {
			return ctx.Err()
		}
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		switch t := tok.(type) {
		case xml.Directive:
			return errors.New("no se admite DOCTYPE") // idioma: no
		case xml.StartElement:
			if len(stack) >= maxXMLDepth || len(t.Name.Local) > maxXMLName {
				return errors.New("XML demasiado anidado o con nombres desmedidos") // idioma: no
			}
			stack = append(stack, t.Name.Local)
			text.Reset()
			long = false
			if under(0, direct...) || under(0, management...) {
				cur = mavenDep{}
			}
		case xml.CharData:
			if text.Len()+len(t) > maxXMLText {
				long = true
			} else {
				text.Write(t)
			}
		case xml.EndElement:
			value := ""
			if !long {
				value = strings.TrimSpace(text.String())
			}
			leaf := stack[len(stack)-1]
			switch {
			case under(0, direct...):
				if len(deps) >= maxPackages {
					b.truncated = true
				} else {
					deps = append(deps, cur)
				}
			case under(0, management...):
				if len(managed) < maxPackages {
					managed = append(managed, cur)
				}
			case under(1, direct...) || under(1, management...):
				cur.set(leaf, value)
			case under(1, "project", "properties"):
				if len(props) < maxProperties && len(value) <= maxExpanded {
					props[leaf] = value
				}
			case under(1, "project", "parent"):
				parent[leaf] = value
			case under(1, "project"):
				if leaf == "groupId" || leaf == "artifactId" || leaf == "version" {
					project[leaf] = value
				}
			}
			stack = stack[:len(stack)-1]
			text.Reset()
		}
	}

	builtin := func(name, value string) {
		if value != "" && len(value) <= maxExpanded {
			props["project."+name], props["pom."+name] = value, value
		}
	}
	for _, field := range []string{"groupId", "version"} {
		if project[field] == "" {
			project[field] = parent[field]
		}
		builtin("parent."+field, parent[field])
	}
	for field, value := range project {
		builtin(field, value)
	}

	coordinates := func(d mavenDep) string {
		group, okG := expand(d.group, props)
		artifact, okA := expand(d.artifact, props)
		if !okG || !okA || group == "" || artifact == "" {
			return ""
		}
		return group + ":" + artifact
	}
	pins := make(map[string]mavenDep, len(managed))
	for _, m := range managed {
		if name := coordinates(m); name != "" {
			pins[name] = m
		}
	}
	for n, d := range deps {
		if n%1024 == 0 && ctx.Err() != nil {
			return ctx.Err()
		}
		name := coordinates(d)
		if name == "" {
			continue
		}
		if d.version == "" {
			d.version = pins[name].version
		}
		if d.scope == "" {
			d.scope = pins[name].scope
		}
		if d.scope == "system" {
			continue
		}
		version, ok := expand(d.version, props)
		if !ok {
			continue
		}
		b.direct(b.add(name, mavenVersion(version), d.scope == "test"))
	}
	return nil
}

// gradle.lockfile: "grupo:artefacto:versión=configuraciones". Es de desarrollo si solo aparece en configuraciones de
// prueba. No dice directos ni aristas.
func parseGradle(ctx context.Context, b *builder, data []byte) error {
	return eachLine(ctx, data, func(line string) {
		line = strings.TrimSpace(line)
		if line == "" || line[0] == '#' {
			return
		}
		coord, configs, ok := strings.Cut(line, "=")
		parts := strings.SplitN(coord, ":", 4)
		if !ok || len(parts) != 3 || parts[0] == "" || parts[1] == "" {
			return
		}
		dev := configs != ""
		for rest := configs; dev && rest != ""; {
			var config string
			config, rest, _ = strings.Cut(rest, ",")
			dev = strings.Contains(strings.ToLower(config), "test")
		}
		b.add(parts[0]+":"+parts[1], parts[2], dev)
	})
}
