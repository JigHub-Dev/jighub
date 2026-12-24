package udiff

import (
	"fmt"
	"path"
	"regexp"
	"strings"
)

// blockedNames son los nombres de claves de jig (is_blocked_name, jig-scan/src/rules.rs). Si en un proyecto frenan lo dice
// internal/reglaclaves: fuera de él no se pregunta por esta lista.
var blockedNames = regexp.MustCompile(`^(\.env(\..*)?|.*\.(pem|key|p12|pfx|keystore)|id_(rsa|ed25519|ecdsa)|\.(npmrc|netrc|pgpass))$`)

// BlockedName dice si jig rechaza un archivo con esa ruta: por su nombre, o por ser `.aws/credentials`.
func BlockedName(p string) bool {
	parts := strings.Split(FoldPath(p), "/")
	n := parts[len(parts)-1]
	if n == ".env.example" {
		return false
	}
	return blockedNames.MatchString(n) || (n == "credentials" && len(parts) > 1 && parts[len(parts)-2] == ".aws")
}

// BlockedWhy explica ese rechazo, en un proyecto sin reglas [scan] escritas, y qué hacer. La excepción nombra env y keys:
// escribir solo el [[scan.allow]] apagaría las dos protecciones.
func BlockedWhy(p string) string {
	const why = "jig no deja entrar archivos de claves ni contraseñas, tampoco confirmándolo. "
	if base := FoldPath(path.Base(p)); base == ".env" || strings.HasPrefix(base, ".env.") {
		return why + "Quítalo; para decir qué variables hacen falta, sube un .env.example sin valores. " + allowHow("env", p)
	}
	return why + "Quítalo y guárdalo fuera del proyecto. " + allowHow("keys", p)
}

func allowHow(class, p string) string {
	return fmt.Sprintf("Si debe versionarse, haz entrar antes en jig.toml [scan] con env = \"block\", keys = \"block\" (lo que [scan] no diga queda apagado) "+
		"y un [[scan.allow]] con class = %q, path = %q y reason = el porqué; jig.toml cambia con una propuesta que se une, o en la web.", class, p)
}
