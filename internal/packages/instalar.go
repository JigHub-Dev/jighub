package packages

// Lo que se copia para instalar y para publicar. Lo usan la ficha web, la API, `jh` y MCP, para que digan lo mismo.

import (
	"fmt"
	"net/url"
	"strings"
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

// Limits son los topes de publicación, en una frase por formato.
func Limits() string {
	return fmt.Sprintf("npm: .tgz de hasta %s (descomprimido, %s y %d archivos). Archivos sueltos: %s cada uno. Por paquete: %s y %d versiones, contando las retiradas. Una versión publicada no se sobrescribe.",
		human(MaxNPMFile), human(MaxUnpacked), MaxTarEntries, human(MaxGenericFile), human(MaxPackageBytes), MaxVersions)
}
