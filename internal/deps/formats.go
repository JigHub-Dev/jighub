package deps

import (
	"bytes"
	"encoding/json"
	"strings"

	"jighub/internal/deps/lockfile"
)

// No todo formato dice qué es directo ni qué es de desarrollo (internal/deps/lockfile deja esos valores en falso). Un «sí» es
// siempre fiable; un «no» solo vale si el formato lo dice, y si no, la web y la API callan en vez de afirmar «indirecta» o «de
// producción».

// says dice si un archivo de bloqueo declara qué es directo y qué es de desarrollo.
func says(path string, data []byte) (direct, dev bool) {
	switch base := path[strings.LastIndexByte(path, '/')+1:]; base {
	case "package-lock.json", "npm-shrinkwrap.json":
		var v struct {
			LockfileVersion int `json:"lockfileVersion"`
		}
		return json.Unmarshal(data, &v) == nil && v.LockfileVersion >= 2, true // en la 1 los directos se infieren
	case "pnpm-lock.yaml", "pom.xml", "build.gradle", "build.gradle.kts", "composer.json", "packages.config":
		return true, true
	case "yarn.lock": // el clásico no lo dice; berry, con el espacio de trabajo dentro
		return bytes.Contains(data, []byte("@workspace:")), false
	case "go.mod", "Cargo.lock", "Gemfile.lock", "Gemfile", "Directory.Packages.props", "Directory.Build.props":
		return true, false
	case "uv.lock": // con el proyecto dentro dice las dos cosas
		local := bytes.Contains(data, []byte("editable = ")) || bytes.Contains(data, []byte("virtual = "))
		return local, local
	case "composer.lock", "Pipfile.lock":
		return false, true
	case "poetry.lock":
		return false, false
	default:
		switch {
		case strings.HasSuffix(base, "gradle.lockfile"):
			return false, true
		case strings.HasPrefix(base, "requirements"):
			return true, false // «de desarrollo» sale del nombre del archivo
		case strings.HasPrefix(base, "packages."): // NuGet
			return true, false
		case lockfile.Declared(base): // lo demás que se declara a mano es directo
			return true, false
		}
	}
	return false, false
}

// known es el valor que se puede afirmar: nil si el formato no lo dice.
func known(value, declared bool) *bool {
	if !value && !declared {
		return nil
	}
	return &value
}

// merge junta lo que dicen dos archivos de la misma versión. Para «directa» basta que uno diga que sí (any); para «de
// desarrollo» tienen que decirlo todos (all). nil es «no se sabe».
func mergeAny(a, b *bool) *bool {
	switch {
	case a != nil && *a:
		return a
	case b != nil && *b:
		return b
	case a == nil || b == nil:
		return nil
	}
	return a
}

func mergeAll(a, b *bool) *bool {
	switch {
	case a != nil && !*a:
		return a
	case b != nil && !*b:
		return b
	case a == nil || b == nil:
		return nil
	}
	return a
}

// Yes dice si consta que es cierto.
func Yes(v *bool) bool { return v != nil && *v }

// No dice si consta que es falso.
func No(v *bool) bool { return v != nil && !*v }
