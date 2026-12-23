package udiff

import (
	"path"
	"regexp"
	"strings"
)

// blockedNames son los nombres que jig no deja entrar nunca (is_blocked_name de jig, jig-scan/src/rules.rs): no hay
// confirmación ni jig.toml que los admita.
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

// BlockedWhy explica ese rechazo y qué hacer.
func BlockedWhy(p string) string {
	const why = "jig no deja entrar archivos de claves ni contraseñas, tampoco confirmándolo. "
	if base := FoldPath(path.Base(p)); base == ".env" || strings.HasPrefix(base, ".env.") {
		return why + "Quítalo; para decir qué variables hacen falta, sube un .env.example sin valores."
	}
	return why + "Quítalo y guárdalo fuera del proyecto."
}
