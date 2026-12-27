package udiff

import (
	"context"
	"path"
	"regexp"
	"strconv"
	"strings"

	"jighub/internal/idioma"
	"jighub/internal/textos"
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
// escribir solo el [[scan.allow]] apagaría las dos protecciones. En español, que es lo que leen la API, MCP y jh.
func BlockedWhy(p string) string { return BlockedWhyIn(idioma.Con(context.Background(), "es"), p) }

// BlockedWhyIn es BlockedWhy en el idioma de ctx.
func BlockedWhyIn(ctx context.Context, p string) string {
	why := textos.RevisionAgentesBloqueadoClaves.T(ctx) + " "
	if base := FoldPath(path.Base(p)); base == ".env" || strings.HasPrefix(base, ".env.") {
		return why + textos.RevisionAgentesBloqueadoEnv.T(ctx) + " " + allowHow(ctx, "env", p)
	}
	return why + textos.RevisionAgentesBloqueadoFuera.T(ctx) + " " + allowHow(ctx, "keys", p)
}

func allowHow(ctx context.Context, class, p string) string {
	return textos.RevisionAgentesBloqueadoExcepcion.T(ctx, strconv.Quote(class), strconv.Quote(p))
}
