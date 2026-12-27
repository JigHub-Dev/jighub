package packages

// Cargo. Lo que llega es hostil: `cargo publish` manda un documento JSON y el .crate en el mismo cuerpo. El .crate se recorre
// sin desempaquetarlo en disco ni ejecutar nada; el nombre, la versión, las dependencias y lo que se enseña se comprueban
// contra el Cargo.toml de dentro, para que no se anuncie una cosa y se instale otra. Una versión en la papelera es un `yank`.
//
// El índice es el disperso (sparse) de «Registry Index»: un archivo por crate, una línea JSON por versión.

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"net/http"
	"path"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/pelletier/go-toml/v2"
)

// Cargo es el formato de Cargo.
const Cargo = "cargo"

// Dónde escucha el registro, bajo la dirección de la instalación. El índice de `…/{org}/` es el público (sin token); el de
// `…/{org}/privado/` pide token para todo (`auth-required`), porque cargo solo lo manda si el registro entero lo pide.
const (
	CargoPath    = "/registry/cargo/"
	CargoPrivate = "privado"
)

// Topes de Cargo.
const (
	MaxCrateFile     int64 = 50 << 20  // el .crate
	MaxCargoDocument       = 2 << 20   // el documento de publicación (lleva el README)
	MaxCargoTOML           = 256 << 10 // el Cargo.toml de dentro
	maxCrateDeps           = 500
	maxCrateFeatures       = 300

	// MaxCargoUpload es el cuerpo de `cargo publish`: las dos partes y sus longitudes.
	MaxCargoUpload = MaxCrateFile + MaxCargoDocument + 8

	cratesIOIndex = "https://github.com/rust-lang/crates.io-index"
)

var (
	// Empieza por letra y no pasa de 64, como en crates.io; en minúsculas.
	crateRe   = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,63}$`)
	cargoWord = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_+-]{0,63}$`)
	// Nombres que Windows no deja usar como archivo.
	windowsNames = regexp.MustCompile(`^(con|prn|aux|nul|com[0-9]|lpt[0-9])$`)
)

func init() {
	formats[Cargo] = format{validName: ValidCrateName, validVersion: ValidSemver, maxFile: MaxCrateFile, autoLatest: true, semver: true,
		help: cargoHelp, usage: cargoUsage,
		limits: fmt.Sprintf("Cargo: .crate de hasta %s (descomprimido, %s y %d archivos).", human(MaxCrateFile), human(MaxUnpacked), MaxTarEntries)} // idioma: no (lo recibe el cliente de paquetes o la API)
}

// ValidCrateName dice si es un nombre de crate que este registro admite.
func ValidCrateName(n string) bool { return crateRe.MatchString(n) && !windowsNames.MatchString(n) }

// CargoCanonical es la forma con la que dos nombres son el mismo crate: `-` y `_` no distinguen.
func CargoCanonical(n string) string { return strings.ReplaceAll(n, "_", "-") }

// CargoIndexPath es dónde está el archivo de un crate en el índice.
func CargoIndexPath(n string) string {
	switch len(n) {
	case 0:
		return ""
	case 1:
		return "1/" + n
	case 2:
		return "2/" + n
	case 3:
		return "3/" + n[:1] + "/" + n
	}
	return n[:2] + "/" + n[2:4] + "/" + n
}

// CargoRegistry es el nombre con el que la organización se escribe en .cargo/config.toml: cargo no admite que empiece por
// número ni el nombre `crates-io`.
func CargoRegistry(org string) string {
	out := strings.ReplaceAll(org, ".", "-")
	if out == "" || out[0] >= '0' && out[0] <= '9' || out == "crates-io" {
		out = "org-" + out
	}
	return out
}

// CargoTokenVar es la variable de entorno en la que cargo busca el token de ese registro.
func CargoTokenVar(org string) string {
	return "CARGO_REGISTRIES_" + strings.ToUpper(strings.ReplaceAll(CargoRegistry(org), "-", "_")) + "_TOKEN"
}

// CargoBase es la dirección bajo la que cuelgan el índice y la API de la organización (sin barra final).
func CargoBase(base, org string, private bool) string {
	out := strings.TrimRight(base, "/") + CargoPath + org
	if private {
		out += "/" + CargoPrivate
	}
	return out
}

// CargoConfig son las líneas de .cargo/config.toml que declaran el registro.
func CargoConfig(base, org string, private bool) string {
	return "[registries." + CargoRegistry(org) + "]\nindex = \"sparse+" + CargoBase(base, org, private) +
		"/\"\ncredential-provider = \"cargo:token\""
}

func cargoHelp(p Place) Help {
	reg := CargoRegistry(p.Org)
	export := "export " + CargoTokenVar(p.Org) + "=\"$JIGHUB_TOKEN\"\n"
	install := "cargo add NOMBRE --registry " + reg // idioma: no (la web lo traduce con HelpForIn y UsageIn)
	if p.Private {
		install = export + install
	}
	return Help{Label: "Cargo", ConfigName: ".cargo/config.toml", Config: CargoConfig(p.Base, p.Org, p.Private),
		Publish: "# en Cargo.toml: repository = \"" + p.Base + "/" + p.Org + "/" + p.Project + "\" (o que el crate se llame " + p.Project + ")\n" + // idioma: no (la web lo traduce con HelpForIn y UsageIn)
			export + "cargo publish --registry " + reg,
		Install: install}
}

func cargoUsage(p Place, pkg Package, v Version) (string, string, string) {
	cmd := ""
	if v.Version != "" {
		number, _, _ := strings.Cut(v.Version, "+") // un requisito no lleva lo de tras «+»
		cmd = "cargo add " + pkg.Name + "@" + number + " --registry " + CargoRegistry(p.Org)
		if p.Private {
			cmd = "export " + CargoTokenVar(p.Org) + "=\"$JIGHUB_TOKEN\"\n" + cmd
		}
	}
	return ".cargo/config.toml", CargoConfig(p.Base, p.Org, p.Private), cmd
}

// CargoMeta es el documento de `cargo publish` («Registry Web API»). Solo lo que se usa: lo demás sale del Cargo.toml.
type CargoMeta struct {
	Name     string              `json:"name"`
	Vers     string              `json:"vers"`
	Deps     []cargoPublishDep   `json:"deps"`
	Features map[string][]string `json:"features"`
}

type cargoPublishDep struct {
	Name     string   `json:"name"`
	Req      string   `json:"version_req"`
	Features []string `json:"features"`
	Optional bool     `json:"optional"`
	Default  bool     `json:"default_features"`
	Target   *string  `json:"target"`
	Kind     string   `json:"kind"`
	Registry *string  `json:"registry"`
	Rename   *string  `json:"explicit_name_in_toml"`
}

var errCargoBody = invalid("La publicación no tiene la forma de `cargo publish`.") // idioma: no (lo recibe el cliente de paquetes o la API)

// cargoRead: un cuerpo cortado no es la forma que se espera; uno que pasa del tope se dice como tal.
func cargoRead(err error) error {
	var big *http.MaxBytesError
	if errors.As(err, &big) {
		return err
	}
	return errCargoBody
}

// ReadCargoPublish lee del cuerpo de `cargo publish` el documento y cuánto mide el .crate, que queda por leer en r.
func ReadCargoPublish(r io.Reader) (CargoMeta, int64, error) {
	var meta CargoMeta
	var n [4]byte
	if _, err := io.ReadFull(r, n[:]); err != nil {
		return meta, 0, cargoRead(err)
	}
	size := binary.LittleEndian.Uint32(n[:])
	if size > MaxCargoDocument {
		return meta, 0, tooBig("Los metadatos de la publicación pasan de %s: acorta el README.", human(MaxCargoDocument)) // idioma: no (lo recibe el cliente de paquetes o la API)
	}
	raw := make([]byte, size)
	if _, err := io.ReadFull(r, raw); err != nil {
		return meta, 0, cargoRead(err)
	}
	if json.Unmarshal(raw, &meta) != nil {
		return meta, 0, errCargoBody
	}
	if _, err := io.ReadFull(r, n[:]); err != nil {
		return meta, 0, cargoRead(err)
	}
	length := int64(binary.LittleEndian.Uint32(n[:]))
	if length > MaxCrateFile {
		return meta, 0, tooBig("El .crate pasa el tope de %s. Deja fuera lo que no haga falta (`exclude` en Cargo.toml; `cargo package --list` enseña qué va).", human(MaxCrateFile)) // idioma: no (lo recibe el cliente de paquetes o la API)
	}
	return meta, length, nil
}

// Crate es lo que se saca de un .crate sin desempaquetarlo.
type Crate struct {
	Readme string
	// Declared es `repository` y `package.metadata.jighub`, con la forma de package.json: dicen de qué proyecto y @N es.
	Declared map[string]any
	doc      map[string]any // el Cargo.toml
}

// InspectCrate recorre el .crate de name y version: cuenta archivos y tamaño descomprimido, rechaza rutas que se salgan de su
// carpeta y enlaces, y lee solo el Cargo.toml y el README.
func InspectCrate(r io.Reader, name, version string) (Crate, error) {
	return inspectCrate(r, name, version, MaxTarEntries, MaxUnpacked)
}

func inspectCrate(r io.Reader, name, version string, maxEntries int, maxBytes int64) (Crate, error) {
	var out Crate
	bad := invalid("El archivo no es un .crate válido.") // idioma: no (lo recibe el cliente de paquetes o la API)
	gz, err := gzip.NewReader(r)
	if err != nil {
		return out, bad
	}
	limited := &io.LimitedReader{R: gz, N: maxBytes + 1}                                         // cuenta todo lo que sale de gzip
	big := func() error { return tooBig("El crate descomprimido pasa de %s.", human(maxBytes)) } // idioma: no (lo recibe el cliente de paquetes o la API)
	tr := tar.NewReader(limited)
	root := name + "-" + version
	var manifest []byte
	for n := 0; ; n++ {
		h, err := tr.Next()
		if limited.N <= 0 {
			return out, big()
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return out, bad
		}
		if n >= maxEntries {
			return out, tooBig("El crate trae más de %d archivos.", maxEntries) // idioma: no (lo recibe el cliente de paquetes o la API)
		}
		switch h.Typeflag {
		case tar.TypeDir, tar.TypeXGlobalHeader:
			continue
		case tar.TypeReg:
		default:
			return out, invalid("El crate trae enlaces o archivos especiales: solo se admiten archivos y carpetas.") // idioma: no (lo recibe el cliente de paquetes o la API)
		}
		file := h.Name
		if strings.ContainsAny(file, "\\\x00") || path.Clean(file) != file {
			return out, invalid("El crate trae una ruta que no se admite: %q.", clip(file)) // idioma: no (lo recibe el cliente de paquetes o la API)
		}
		rest, inside := strings.CutPrefix(file, root+"/")
		if !inside {
			return out, invalid("Todo el crate tiene que ir dentro de la carpeta %q.", root) // idioma: no (lo recibe el cliente de paquetes o la API)
		}
		// Donde no se distinguen mayúsculas, otro nombre puede escribir encima del que se comprobó.
		folded := strings.TrimRight(rest, ". ")
		folded, _, _ = strings.Cut(folded, ":")
		if rest != "Cargo.toml" && strings.EqualFold(folded, "Cargo.toml") {
			return out, invalid("El crate trae %q, que en algunos sistemas sustituye a Cargo.toml.", clip(rest)) // idioma: no (lo recibe el cliente de paquetes o la API)
		}
		switch {
		case rest == "Cargo.toml":
			if manifest != nil {
				return out, invalid("El crate trae dos Cargo.toml.") // idioma: no (lo recibe el cliente de paquetes o la API)
			}
			if h.Size > MaxCargoTOML {
				return out, tooBig("Cargo.toml pasa de %s.", human(MaxCargoTOML)) // idioma: no (lo recibe el cliente de paquetes o la API)
			}
			if manifest, err = io.ReadAll(io.LimitReader(tr, MaxCargoTOML)); err != nil {
				return out, bad
			}
		case strings.EqualFold(rest, "README.md") || out.Readme == "" && strings.EqualFold(rest, "README"):
			raw, err := io.ReadAll(io.LimitReader(tr, MaxReadme))
			if err != nil {
				return out, bad
			}
			out.Readme = strings.ToValidUTF8(strings.ReplaceAll(string(raw), "\x00", ""), "")
		}
	}
	// Lo que quede tras el final del tar también se cuenta, y se comprueba la suma de gzip.
	if _, err := io.Copy(io.Discard, limited); err != nil {
		return out, bad
	}
	if limited.N <= 0 {
		return out, big()
	}
	if manifest == nil {
		return out, invalid("El crate no trae Cargo.toml.") // idioma: no (lo recibe el cliente de paquetes o la API)
	}
	if toml.Unmarshal(manifest, &out.doc) != nil {
		return out, invalid("El Cargo.toml del crate no se puede leer.") // idioma: no (lo recibe el cliente de paquetes o la API)
	}
	pkg := out.packageTable()
	if tomlString(pkg["name"]) != name || tomlString(pkg["version"]) != version {
		return out, invalid("El Cargo.toml del archivo dice otro nombre u otra versión que la publicación.") // idioma: no (lo recibe el cliente de paquetes o la API)
	}
	out.Declared = map[string]any{"repository": tomlString(pkg["repository"])}
	meta, _ := pkg["metadata"].(map[string]any)
	if j, ok := meta["jighub"].(map[string]any); ok {
		// Por JSON, para que los números lleguen como en package.json.
		var plain map[string]any
		raw, err := json.Marshal(j)
		if err == nil && json.Unmarshal(raw, &plain) == nil {
			out.Declared["jighub"] = plain
		}
	}
	return out, nil
}

func (c Crate) packageTable() map[string]any {
	if p, ok := c.doc["package"].(map[string]any); ok {
		return p
	}
	p, _ := c.doc["project"].(map[string]any)
	return p
}

func tomlString(v any) string { s, _ := v.(string); return s }

// dependencies son las del Cargo.toml, cada una como «clase|objetivo|nombre escrito|crate».
func (c Crate) dependencies() []string {
	var out []string
	add := func(t map[string]any, target string) {
		for _, k := range []struct{ table, kind string }{{"dependencies", "normal"}, {"dev-dependencies", "dev"}, {"dev_dependencies", "dev"},
			{"build-dependencies", "build"}, {"build_dependencies", "build"}} {
			deps, _ := t[k.table].(map[string]any)
			for name, d := range deps {
				real := name
				if m, ok := d.(map[string]any); ok && tomlString(m["package"]) != "" {
					real = tomlString(m["package"])
				}
				out = append(out, k.kind+"|"+target+"|"+name+"|"+real)
			}
		}
	}
	add(c.doc, "")
	targets, _ := c.doc["target"].(map[string]any)
	for spec, t := range targets {
		if m, ok := t.(map[string]any); ok {
			add(m, spec)
		}
	}
	slices.Sort(out)
	return out
}

func (c Crate) features() map[string][]string {
	out := map[string][]string{}
	table, _ := c.doc["features"].(map[string]any)
	for name, v := range table {
		list, _ := v.([]any)
		out[name] = []string{}
		for _, x := range list {
			out[name] = append(out[name], tomlString(x))
		}
	}
	return out
}

// cargoIndexDep es una dependencia como la escribe el índice, que no es como la manda `cargo publish`.
type cargoIndexDep struct {
	Name     string   `json:"name"`
	Req      string   `json:"req"`
	Features []string `json:"features"`
	Optional bool     `json:"optional"`
	Default  bool     `json:"default_features"`
	Target   *string  `json:"target"`
	Kind     string   `json:"kind"`
	Registry *string  `json:"registry"`
	Package  *string  `json:"package"`
}

// cargoIndexData es lo de una versión que solo sabe el índice; se guarda en el manifiesto, bajo `index`.
type cargoIndexData struct {
	Deps        []cargoIndexDep     `json:"deps"`
	Features    map[string][]string `json:"features"`
	Features2   map[string][]string `json:"features2,omitempty"`
	Links       *string             `json:"links"`
	V           int                 `json:"v,omitempty"`
	RustVersion string              `json:"rust_version,omitempty"`
}

// CargoManifest comprueba que las dependencias y las features anunciadas son las del Cargo.toml y arma lo que se guarda.
func CargoManifest(meta CargoMeta, c Crate) (json.RawMessage, error) {
	differs := invalid("Las dependencias o las features anunciadas no son las del Cargo.toml del archivo.") // idioma: no (lo recibe el cliente de paquetes o la API)
	if len(meta.Deps) > maxCrateDeps || len(meta.Features) > maxCrateFeatures {
		return nil, tooBig("Un crate admite hasta %d dependencias y %d features.", maxCrateDeps, maxCrateFeatures) // idioma: no (lo recibe el cliente de paquetes o la API)
	}
	idx := cargoIndexData{Deps: []cargoIndexDep{}, Features: map[string][]string{}}
	var declared []string
	for _, d := range meta.Deps {
		if d.Kind == "" {
			d.Kind = "normal"
		}
		written, target := d.Name, ""
		out := cargoIndexDep{Name: d.Name, Req: d.Req, Features: d.Features, Optional: d.Optional, Default: d.Default,
			Target: d.Target, Kind: d.Kind, Registry: d.Registry}
		if d.Rename != nil {
			written, out.Name, out.Package = *d.Rename, *d.Rename, &d.Name
		}
		if d.Target != nil {
			target = *d.Target
		}
		if out.Features == nil {
			out.Features = []string{}
		}
		if !cargoWord.MatchString(d.Name) || !cargoWord.MatchString(written) || len(d.Req) > 256 ||
			d.Kind != "normal" && d.Kind != "dev" && d.Kind != "build" {
			return nil, invalid("El crate trae una dependencia que no se admite.") // idioma: no (lo recibe el cliente de paquetes o la API)
		}
		declared = append(declared, d.Kind+"|"+target+"|"+written+"|"+d.Name)
		idx.Deps = append(idx.Deps, out)
	}
	slices.Sort(declared)
	real := c.features()
	if !slices.Equal(declared, c.dependencies()) || len(real) != len(meta.Features) {
		return nil, differs
	}
	for name, list := range meta.Features {
		want, ok := real[name]
		if !ok || !slices.Equal(slices.Sorted(slices.Values(want)), slices.Sorted(slices.Values(list))) {
			return nil, differs
		}
		// La sintaxis nueva (`dep:` y `?/`) va aparte, con `v: 2`: un cargo viejo no la entiende.
		if slices.ContainsFunc(list, func(v string) bool { return strings.HasPrefix(v, "dep:") || strings.Contains(v, "?/") }) {
			if idx.Features2 == nil {
				idx.Features2, idx.V = map[string][]string{}, 2
			}
			idx.Features2[name] = list
			continue
		}
		if list == nil {
			list = []string{}
		}
		idx.Features[name] = list
	}
	pkg := c.packageTable()
	if links := tomlString(pkg["links"]); links != "" {
		idx.Links = &links
	}
	idx.RustVersion = tomlString(pkg["rust-version"])
	out := map[string]any{"index": idx}
	for _, k := range []string{"description", "license", "license-file", "repository", "homepage", "documentation"} {
		if v := tomlString(pkg[k]); v != "" {
			out[k] = v
		}
	}
	for _, k := range []string{"keywords", "categories"} {
		list, _ := pkg[k].([]any)
		var words []string
		for _, x := range list {
			if v := tomlString(x); v != "" {
				words = append(words, v)
			}
		}
		if len(words) > 0 {
			out[k] = words
		}
	}
	raw, err := json.Marshal(out)
	if err != nil || bytes.Contains(raw, []byte(`\u0000`)) {
		return nil, invalid("Cargo.toml lleva caracteres que no se admiten.") // idioma: no (lo recibe el cliente de paquetes o la API)
	}
	if len(raw) > MaxManifest {
		return nil, tooBig("Los metadatos pasan de %s.", human(MaxManifest)) // idioma: no (lo recibe el cliente de paquetes o la API)
	}
	return raw, nil
}

// CargoIndex arma el archivo del índice: una línea por versión, la más vieja primero. Una versión retirada no está (no hay
// archivo que bajar); la de la papelera está como `yanked`. vs llega de VersionsWithManifest. Sin ninguna, nil.
func CargoIndex(name string, vs []Version) ([]byte, error) {
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	for i := len(vs) - 1; i >= 0; i-- {
		v := vs[i]
		if !v.Retracted.IsZero() || v.File == nil {
			continue
		}
		var stored struct {
			Index cargoIndexData `json:"index"`
		}
		if err := json.Unmarshal(v.Manifest, &stored); err != nil {
			return nil, err
		}
		if err := enc.Encode(struct {
			Name    string `json:"name"`
			Vers    string `json:"vers"`
			Cksum   string `json:"cksum"`
			Yanked  bool   `json:"yanked"`
			Pubtime string `json:"pubtime"`
			cargoIndexData
		}{name, v.Version, v.File.SHA256, !v.Trashed.IsZero(), v.Published.UTC().Format(time.RFC3339), stored.Index}); err != nil {
			return nil, err
		}
	}
	return out.Bytes(), nil
}

// cargoLocks deja de una en una las publicaciones de nombres que son el mismo crate (`a-b` y `a_b`).
var cargoLocks [16]sync.Mutex

// PublishCargo es Publish con las dos reglas de Cargo: `-` y `_` no hacen otro crate, y lo de tras «+» no hace otra versión.
func (s *Service) PublishCargo(ctx context.Context, in Publication) (Package, Version, error) {
	canon := CargoCanonical(in.Name)
	h := fnv.New32a()
	_, _ = h.Write(in.Project.OrgID[:])
	_, _ = h.Write([]byte(canon))
	m := &cargoLocks[h.Sum32()%uint32(len(cargoLocks))]
	m.Lock()
	defer m.Unlock()
	var clash, used bool
	err := s.db.QueryRow(ctx, `SELECT
		EXISTS (SELECT 1 FROM package_numbers WHERE org_id = $1 AND format = $2 AND replace(name, '_', '-') = $3 AND name <> $4),
		EXISTS (SELECT 1 FROM package_numbers n JOIN packages k ON k.org_id = n.org_id AND k.format = n.format AND k.name = n.name
			WHERE n.org_id = $1 AND n.format = $2 AND n.name = $4 AND k.project_id = $5 AND split_part(n.version, '+', 1) = split_part($6, '+', 1))`,
		in.Project.OrgID, Cargo, canon, in.Name, in.Project.ID, in.Version).Scan(&clash, &used)
	switch {
	case err != nil:
		return Package{}, Version{}, err
	case clash: // no dice cuál es el otro: puede ser de un proyecto privado
		return Package{}, Version{}, fail(http.StatusConflict, "name_taken", "Ese nombre no está disponible en esta organización (en Cargo, `-` y `_` son el mismo nombre). Elige otro.") // idioma: no (lo recibe el cliente de paquetes o la API)
	case used:
		return Package{}, Version{}, conflict("La versión %s de «%s» ya se usó: no se sobrescribe, ni siquiera si se retiró o está en la papelera. Sube el número.", in.Version, in.Name) // idioma: no (lo recibe el cliente de paquetes o la API)
	}
	return s.Publish(ctx, in)
}

// CargoDescriptions es la descripción de la última versión vigente de cada paquete, para `cargo search`.
func (s *Service) CargoDescriptions(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]string, error) {
	rows, err := s.db.Query(ctx, `SELECT DISTINCT ON (package_id) package_id, coalesce(manifest->>'description', '') FROM package_versions
		WHERE package_id = ANY($1) AND retracted_at IS NULL AND trashed_at IS NULL ORDER BY package_id, published_at DESC`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[uuid.UUID]string{}
	for rows.Next() {
		var id uuid.UUID
		var text string
		if err := rows.Scan(&id, &text); err != nil {
			return nil, err
		}
		out[id] = text
	}
	return out, rows.Err()
}
