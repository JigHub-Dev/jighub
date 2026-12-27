package packages

// Lo que se copia para instalar y para publicar. Lo usan la ficha web, la API, `jh` y MCP, para que digan lo mismo.

import (
	"context"
	"fmt"
	"net/url"
	"strings"

	"jighub/internal/idioma"
	"jighub/internal/textos"
)

// Dónde escuchan los registros, bajo la dirección de la instalación.
const (
	NPMPath     = "/registry/npm/"
	GenericPath = "/registry/generic/"
)

// NPMRC son las líneas de .npmrc que apuntan la organización a esta instalación; con auth, la del token de JIGHUB_TOKEN.
func NPMRC(base, org string, auth bool) string {
	base = strings.TrimRight(base, "/")
	out := "@" + org + ":registry=" + base + NPMPath
	if auth {
		_, host, _ := strings.Cut(base, "//") // .npmrc nombra el registro sin el esquema
		out += "\n//" + host + NPMPath + ":_authToken=${JIGHUB_TOKEN}"
	}
	return out
}

// GenericURL es la dirección del archivo de una versión genérica.
func GenericURL(base, org, project, name, version, file string) string {
	return strings.TrimRight(base, "/") + GenericPath + org + "/" + project + "/" + name + "/" + version + "/" + url.PathEscape(file)
}

// DownloadCommand baja un archivo genérico y comprueba su SHA-256. El nombre lo escribió quien publicó: va entrecomillado.
func DownloadCommand(address, file, sha256 string, auth bool) string {
	out := "curl -fL -o " + quote(file)
	if auth {
		out += ` -H "Authorization: Bearer $JIGHUB_TOKEN"`
	}
	return out + " " + quote(address) + "\necho " + quote(sha256+"  "+file) + " | sha256sum -c"
}

func quote(v string) string { return "'" + strings.ReplaceAll(v, "'", `'\''`) + "'" }

// Place es desde dónde se usa un paquete: la dirección de la instalación, la organización y el proyecto.
type Place struct {
	Base, Org, Project string
	Private            bool // leer pide token
}

// Help es cómo se publica y se instala un formato aquí, con NOMBRE, VERSION y ARCHIVO por rellenar.
type Help struct {
	Format, Label      string
	ConfigName, Config string
	Publish, Install   string
}

var order = []string{NPM, Generic, Cargo, PyPI, OCI}

// Formats son los formatos, en el orden en que se enseñan.
func Formats() []string { return order }

// Label es el nombre de un formato para una persona.
func Label(f string) string {
	if fn := formats[f].help; fn != nil {
		return fn(Place{}).Label
	}
	return f
}

// HelpFor es la ayuda de un formato en ese sitio.
func HelpFor(f string, p Place) Help {
	p.Base = strings.TrimRight(p.Base, "/")
	if fn := formats[f].help; fn != nil {
		h := fn(p)
		h.Format = f
		return h
	}
	return Help{Format: f, Label: f}
}

// Usage es lo que se copia para instalar esa versión: la configuración (puede no haber) y la orden.
func Usage(p Place, pkg Package, v Version) (configName, config, command string) {
	p.Base = strings.TrimRight(p.Base, "/")
	if fn := formats[pkg.Format].usage; fn != nil {
		return fn(p, pkg, v)
	}
	return "", "", ""
}

// Limits son los topes de publicación.
func Limits() string {
	var out []string
	for _, f := range order {
		if l := formats[f].limits; l != "" {
			out = append(out, l)
		}
	}
	return strings.Join(out, " ") + " " + packageLimits()
}

// packageLimits son los topes que valen para todos los formatos.
func packageLimits() string {
	return fmt.Sprintf("Por paquete: %s y %d versiones, contando las retiradas. Una versión publicada no se sobrescribe.", // idioma: no (lo recibe el cliente de paquetes o la API)
		human(MaxPackageBytes), MaxVersions)
}

func npmLimits() string {
	return fmt.Sprintf("npm: .tgz de hasta %s (descomprimido, %s y %d archivos).", human(MaxNPMFile), human(MaxUnpacked), MaxTarEntries) // idioma: no (lo recibe el cliente de paquetes o la API)
}

func genericLimits() string {
	return fmt.Sprintf("Archivos sueltos: %s cada uno.", human(MaxGenericFile)) // idioma: no (lo recibe el cliente de paquetes o la API)
}

func npmHelp(p Place) Help {
	return Help{Label: "npm", ConfigName: ".npmrc", Config: NPMRC(p.Base, p.Org, true),
		Publish: `# en package.json: "name": "@` + p.Org + `/NOMBRE", "jighub": { "project": "` + p.Project + `" }` + "\nnpm publish", // idioma: no (la web lo traduce con HelpForIn y UsageIn)
		Install: "npm install @" + p.Org + "/NOMBRE"}                                                                                  // idioma: no (la web lo traduce con HelpForIn y UsageIn)
}

func npmUsage(p Place, pkg Package, v Version) (string, string, string) {
	cmd := ""
	if v.Version != "" {
		cmd = "npm install @" + p.Org + "/" + pkg.Name + "@" + v.Version // idioma: no (la web lo traduce con HelpForIn y UsageIn)
	}
	return ".npmrc", NPMRC(p.Base, p.Org, p.Private), cmd
}

func genericHelp(p Place) Help {
	file := GenericURL(p.Base, p.Org, p.Project, "NOMBRE", "VERSION", "ARCHIVO")
	return Help{Label: "archivos",
		Publish: `curl --fail-with-body -X PUT -H "Authorization: Bearer $JIGHUB_TOKEN" --data-binary @ARCHIVO '` + file + "'", // idioma: no (la web lo traduce con HelpForIn y UsageIn)
		Install: `curl -fL -o ARCHIVO -H "Authorization: Bearer $JIGHUB_TOKEN" '` + file + "'"}                                 // idioma: no (la web lo traduce con HelpForIn y UsageIn)
}

func genericUsage(p Place, pkg Package, v Version) (string, string, string) {
	if v.File == nil {
		return "", "", ""
	}
	return "", "", DownloadCommand(GenericURL(p.Base, p.Org, p.Project, pkg.Name, v.Version, v.File.Name), v.File.Name, v.File.SHA256, p.Private)
}

// ayudaEn pasa al idioma de ctx lo que la ayuda de un formato le dice a una persona; las órdenes no cambian.
func ayudaEn(ctx context.Context) *strings.Replacer {
	es := textos.EntregaAES()
	var pairs []string
	for _, t := range []idioma.Texto{textos.EntregaEPkgAyudaPackageJSON, textos.EntregaEPkgAyudaCargoToml, textos.EntregaEPkgAyudaNombreCrate, textos.EntregaEPkgAyudaPyproject, textos.EntregaEPkgAyudaTwine, textos.EntregaEPkgAyudaUv, textos.EntregaEPkgAyudaPip, textos.EntregaEPkgAyudaNombre, textos.EntregaEPkgAyudaArchivo} {
		pairs = append(pairs, t.T(es), t.T(ctx))
	}
	return strings.NewReplacer(pairs...)
}

// LabelIn es Label en el idioma de ctx.
func LabelIn(ctx context.Context, f string) string {
	switch f {
	case Generic:
		return textos.EntregaEPkgFormatoArchivos.T(ctx)
	case OCI:
		return textos.EntregaEPkgFormatoContenedores.T(ctx)
	}
	return Label(f)
}

// HelpForIn es HelpFor para la web, en el idioma de ctx.
func HelpForIn(ctx context.Context, f string, p Place) Help {
	h, in := HelpFor(f, p), ayudaEn(ctx)
	h.Label = LabelIn(ctx, f)
	h.Config, h.Publish, h.Install = in.Replace(h.Config), in.Replace(h.Publish), in.Replace(h.Install)
	return h
}

// UsageIn es Usage para la web, en el idioma de ctx.
func UsageIn(ctx context.Context, p Place, pkg Package, v Version) (configName, config, command string) {
	configName, config, command = Usage(p, pkg, v)
	in := ayudaEn(ctx)
	return configName, in.Replace(config), in.Replace(command)
}
