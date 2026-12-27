package packages

// El formato de PyPI (Python): los nombres (PEP 503), las versiones (PEP 440), los nombres de archivo de ruedas y sdist, y
// publicar sin que dos escrituras de lo mismo pasen por cosas distintas. El protocolo está en internal/web/registro_pypi.go.

import (
	"context"
	"fmt"
	"hash/fnv"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/deps/osv"
)

// PyPI es el formato de PyPI.
const PyPI = "pypi"

// PyPIPath es donde escucha el registro: `{PyPIPath}{org}/` recibe las subidas y `{PyPIPath}{org}/simple/` es el índice.
const PyPIPath = "/registry/pypi/"

// MaxPyPIFile es el tope de una rueda o un sdist, como el de pypi.org.
const MaxPyPIFile int64 = 100 << 20

func init() {
	formats[PyPI] = format{validName: validPyPIName, validVersion: validPyPIVersion, maxFile: MaxPyPIFile,
		autoLatest: true, multiFile: true, help: pypiHelp, usage: pypiUsage,
		limits: fmt.Sprintf("PyPI: cada rueda o sdist, hasta %s; %d archivos por versión.", human(MaxPyPIFile), maxFiles)} // idioma: no (lo recibe el cliente de paquetes o la API)
}

var (
	pypiRawName = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9._-]*[A-Za-z0-9])?$`)
	pypiName    = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
	pypiRuns    = regexp.MustCompile(`[-_.]+`)
	// La forma canónica de PEP 440 (su apéndice), sin versión local.
	pypiCanonical = regexp.MustCompile(`^([1-9][0-9]*!)?(0|[1-9][0-9]*)(\.(0|[1-9][0-9]*))*((a|b|rc)(0|[1-9][0-9]*))?(\.post(0|[1-9][0-9]*))?(\.dev(0|[1-9][0-9]*))?$`)
	// Las otras formas de escribirlo que PEP 440 admite.
	pypiLoose = regexp.MustCompile(`^v?(?:([0-9]+)!)?([0-9]+(?:\.[0-9]+)*)` +
		`(?:[-_.]?(alpha|a|beta|b|preview|pre|c|rc)[-_.]?([0-9]+)?)?` +
		`(?:-([0-9]+)|[-_.]?(post|rev|r)[-_.]?([0-9]+)?)?` +
		`(?:[-_.]?(dev)[-_.]?([0-9]+)?)?$`)
	pypiTag = regexp.MustCompile(`^[A-Za-z0-9_.]+$`)
)

func validPyPIName(n string) bool { return len(n) <= 128 && pypiName.MatchString(n) }

func validPyPIVersion(v string) bool { return len(v) <= 128 && pypiCanonical.MatchString(v) }

// PyPIName normaliza un nombre de proyecto de Python (PEP 503); false si no lo es.
func PyPIName(raw string) (string, bool) {
	if len(raw) > 128 || !pypiRawName.MatchString(raw) {
		return "", false
	}
	return strings.ToLower(pypiRuns.ReplaceAllString(raw, "-")), true
}

// PyPIVersion es la forma canónica de una versión de PEP 440; false si no lo es. Las locales («+…») no se admiten, como en
// pypi.org: `==1.0` también instalaría 1.0+otra, así que publicarla sería cambiar la 1.0.
func PyPIVersion(raw string) (string, bool) {
	if len(raw) > 128 {
		return "", false
	}
	m := pypiLoose.FindStringSubmatch(strings.ToLower(strings.TrimSpace(raw)))
	if m == nil {
		return "", false
	}
	num := func(s string) string {
		if s = strings.TrimLeft(s, "0"); s == "" {
			return "0"
		}
		return s
	}
	var b strings.Builder
	if e := num(m[1]); e != "0" {
		b.WriteString(e + "!")
	}
	for i, part := range strings.Split(m[2], ".") {
		if i > 0 {
			b.WriteByte('.')
		}
		b.WriteString(num(part))
	}
	switch m[3] {
	case "a", "alpha":
		b.WriteString("a" + num(m[4]))
	case "b", "beta":
		b.WriteString("b" + num(m[4]))
	case "c", "rc", "pre", "preview":
		b.WriteString("rc" + num(m[4]))
	}
	switch {
	case m[5] != "":
		b.WriteString(".post" + num(m[5]))
	case m[6] != "":
		b.WriteString(".post" + num(m[7]))
	}
	if m[8] != "" {
		b.WriteString(".dev" + num(m[9]))
	}
	return b.String(), true
}

// pypiSameVersion: para PEP 440, 1.0 y 1.0.0 son la misma.
func pypiSameVersion(a, b string) bool {
	c, ok := osv.Compare(osv.PyPI, a, b)
	return ok && c == 0
}

// PyPIFile es lo que dice el nombre de un archivo.
type PyPIFile struct {
	Name, Version string // normalizados
	Type          string // bdist_wheel o sdist, como lo llama la subida
	key           string // dos archivos de una versión con la misma clave son el mismo para quien instala
}

// ParsePyPIFile lee `{nombre}-{versión}(-{compilación})?-{python}-{abi}-{plataforma}.whl` o `{nombre}-{versión}.tar.gz`,
// las dos formas de la especificación. pip decide por este nombre qué está instalando.
func ParsePyPIFile(filename string) (PyPIFile, bool) {
	var out PyPIFile
	var name, version string
	if len(filename) > 200 {
		return out, false
	}
	if stem, ok := strings.CutSuffix(filename, ".whl"); ok {
		parts := strings.Split(stem, "-")
		if len(parts) != 5 && len(parts) != 6 {
			return out, false
		}
		for _, p := range parts[2:] {
			if !pypiTag.MatchString(p) {
				return out, false
			}
		}
		if len(parts) == 6 && (parts[2][0] < '0' || parts[2][0] > '9') {
			return out, false
		}
		name, version, out.Type = parts[0], parts[1], "bdist_wheel"
		out.key = "whl " + strings.ToLower(strings.Join(parts[2:], "-"))
	} else if stem, ok := strings.CutSuffix(filename, ".tar.gz"); ok {
		i := strings.LastIndexByte(stem, '-')
		if i < 0 {
			return out, false
		}
		name, version, out.Type, out.key = stem[:i], stem[i+1:], "sdist", "sdist"
	} else {
		return out, false
	}
	var ok1, ok2 bool
	out.Name, ok1 = PyPIName(name)
	out.Version, ok2 = PyPIVersion(version)
	return out, ok1 && ok2
}

// Matches dice si el archivo es de ese paquete (ya normalizado) y esa versión.
func (f PyPIFile) Matches(name, version string) bool {
	return f.Name == name && pypiSameVersion(f.Version, version)
}

// pypiLocks deja de una en una las publicaciones de un paquete: lo que mira PublishPyPI no cambia antes de guardar.
var pypiLocks [32]sync.Mutex

// PublishPyPI es Publish para PyPI: un número escrito de otra forma (1.0 y 1.0.0) es la misma versión, y una versión no
// admite dos archivos que solo se distingan en cómo están escritos.
func (s *Service) PublishPyPI(ctx context.Context, in Publication) (Package, Version, error) {
	h := fnv.New32a()
	_, _ = h.Write(in.Project.OrgID[:])
	_, _ = h.Write([]byte(in.Name))
	m := &pypiLocks[h.Sum32()%uint32(len(pypiLocks))]
	m.Lock()
	defer m.Unlock()

	file, ok := ParsePyPIFile(in.Filename)
	if !ok || !file.Matches(in.Name, in.Version) {
		return Package{}, Version{}, invalid("El nombre del archivo no corresponde a ese paquete y esa versión.") // idioma: no (lo recibe el cliente de paquetes o la API)
	}
	// Los números gastados, también los retirados.
	rows, err := s.db.Query(ctx, `SELECT version FROM package_numbers WHERE org_id = $1 AND format = $2 AND name = $3`, in.Project.OrgID, PyPI, in.Name)
	if err != nil {
		return Package{}, Version{}, err
	}
	used, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return Package{}, Version{}, err
	}
	for _, v := range used {
		if pypiSameVersion(v, in.Version) {
			in.Version = v
			break
		}
	}
	pkg, err := s.Get(ctx, in.Project.OrgID, PyPI, in.Name)
	if err == nil && pkg.ProjectID == in.Project.ID {
		vs, err := s.Versions(ctx, pkg.ID)
		if err != nil {
			return pkg, Version{}, err
		}
		v, _ := Find(vs, in.Version)
		for _, f := range v.Files {
			if other, ok := ParsePyPIFile(f.Name); ok && other.key == file.key {
				return pkg, v, conflict("La versión %s de «%s» ya tiene ese archivo (%s): ninguno se sobrescribe. Sube el número.", v.Version, in.Name, f.Name) // idioma: no (lo recibe el cliente de paquetes o la API)
			}
		}
	}
	return s.Publish(ctx, in)
}

// PyPIRequires es el Requires-Python de cada versión, para el índice: sin leer los manifiestos enteros.
func (s *Service) PyPIRequires(ctx context.Context, pkg uuid.UUID) (map[string]string, error) {
	rows, err := s.db.Query(ctx, `SELECT version, manifest->>'requires_python' FROM package_versions
		WHERE package_id = $1 AND manifest ? 'requires_python'`, pkg)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var v, r string
		if err := rows.Scan(&v, &r); err != nil {
			return nil, err
		}
		out[v] = r
	}
	return out, rows.Err()
}

// FileTime es cuándo llegó ese archivo, que en un formato de varios puede ser después que su versión (`uv --exclude-newer`
// mira la de cada archivo). Si no se sabe, la de la versión.
func (s *Service) FileTime(v Version, f File) time.Time {
	if info, err := os.Stat(filepath.Join(s.dir, f.key)); err == nil && info.ModTime().After(v.Published) {
		return info.ModTime()
	}
	return v.Published
}

// ---------- lo que se copia ----------

// PyPIIndex es el índice «simple» de la organización; con auth, con el token de JIGHUB_TOKEN, que pip y uv expanden en un
// requirements.txt y la terminal en una orden, sin que quede escrito.
func PyPIIndex(base, org string, auth bool) string {
	out := strings.TrimRight(base, "/") + PyPIPath + org + "/simple/"
	if auth {
		out = strings.Replace(out, "//", "//__token__:${JIGHUB_TOKEN}@", 1)
	}
	return out
}

const pypiWarning = "# --index-url, nunca --extra-index-url: con dos índices pip toma la versión más alta de cualquiera y alguien puede\n" + // idioma: no (la web lo traduce con HelpForIn y UsageIn)
	"# publicar en pypi.org un paquete con tu nombre." // idioma: no (la web lo traduce con HelpForIn y UsageIn)

// pypiTrust es lo que pip pide para un índice sin TLS: sin ello no encuentra nada y no dice por qué.
func pypiTrust(base string) string {
	u, err := url.Parse(base)
	if err != nil || u.Scheme != "http" {
		return ""
	}
	return "--trusted-host " + u.Host
}

func pypiHelp(p Place) Help {
	trust, flag := pypiTrust(p.Base), ""
	if trust != "" {
		trust, flag = trust+"\n", trust+" "
	}
	upload := p.Base + PyPIPath + p.Org + "/"
	index := PyPIIndex(p.Base, p.Org, p.Private)
	return Help{Label: "PyPI", ConfigName: "requirements.txt",
		Config: pypiWarning + "\n--index-url " + index + "\n" + trust + "NOMBRE==VERSION",
		Publish: `# en pyproject.toml: [project.urls] jighub = "` + p.Base + "/" + p.Org + "/" + p.Project + `"` + "\nuv build\n" + // idioma: no (la web lo traduce con HelpForIn y UsageIn)
			`UV_PUBLISH_TOKEN="$JIGHUB_TOKEN" uv publish --publish-url '` + upload + "' dist/*\n" + // idioma: no (la web lo traduce con HelpForIn y UsageIn)
			`# o con twine: TWINE_USERNAME=__token__ TWINE_PASSWORD="$JIGHUB_TOKEN" twine upload --repository-url '` + upload + "' dist/*", // idioma: no (la web lo traduce con HelpForIn y UsageIn)
		Install: pypiWarning + "\n" + `pip install --index-url "` + index + `" ` + flag + `NOMBRE` + "\n" +
			"# si depende de paquetes de pypi.org, con uv (cada nombre sale solo del primer índice que lo tiene):\n" + // idioma: no (la web lo traduce con HelpForIn y UsageIn)
			`uv pip install --index "` + index + `" NOMBRE`}
}

func pypiUsage(p Place, pkg Package, v Version) (string, string, string) {
	index := PyPIIndex(p.Base, p.Org, p.Private)
	trust, flag := pypiTrust(p.Base), ""
	if trust != "" {
		trust, flag = trust+"\n", trust+" "
	}
	config, cmd := pypiWarning+"\n--index-url "+index+"\n"+trust+pkg.Name, ""
	if v.Version != "" {
		config += "==" + v.Version
		cmd = `pip install --index-url "` + index + `" ` + flag + quote(pkg.Name+"=="+v.Version)
	}
	return "requirements.txt", config, cmd
}
