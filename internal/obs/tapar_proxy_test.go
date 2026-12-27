package obs

import (
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"jighub/internal/secretos"
)

// El proxy de ejemplo tapa en su registro lo mismo que Redact: si aquí se suma un parámetro, un trozo de ruta o un prefijo y
// allí no, esta prueba falla. La instalación que escribe su propio Caddyfile copia el bloque «log default» del ejemplo.
func TestElCaddyDeEjemploTapaLoMismoQueElRegistro(t *testing.T) {
	leido := func(ruta string) string {
		b, err := os.ReadFile("../../" + ruta)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	ejemplo := leido("deploy/Caddyfile.ejemplo")
	m := regexp.MustCompile(`(?m)^\s*request>uri regexp "([^"]+)" "\$\{1\}\*\*\*"$`).FindStringSubmatch(ejemplo)
	if m == nil {
		t.Fatal("deploy/Caddyfile.ejemplo no filtra request>uri en su registro")
	}
	proxy := regexp.MustCompile(m[1])
	for _, cabecera := range []string{"Referer", "Hx-Current-Url"} {
		if !strings.Contains(ejemplo, "request>headers>"+cabecera+" delete\n") {
			t.Errorf("deploy/Caddyfile.ejemplo anota la cabecera %s", cabecera)
		}
	}

	parametros := func(expr string) []string {
		lista := regexp.MustCompile(`\(\?:(t\|[a-z_|]+)\)\(\?:=`).FindStringSubmatch(expr)
		if lista == nil {
			t.Fatalf("no encuentro la lista de parámetros en %s", expr)
		}
		out := strings.Split(lista[1], "|")
		slices.Sort(out)
		return out
	}
	nombres := parametros(secretQuery.String())
	if otros := parametros(m[1]); !slices.Equal(nombres, otros) {
		t.Errorf("parámetros: el registro tapa %v y el ejemplo %v", nombres, otros)
	}

	valor := strings.Repeat("Ab3-_x", 4) // armado al vuelo y de mentira
	direcciones := []string{
		"/invitacion/" + valor, "/invitacion//" + valor + "/aceptar", "/invitacion/%20" + valor, "/invitacion/./" + valor,
		"/entrar?volver=%2Finvitacion%2F" + valor,
	}
	for _, n := range nombres {
		direcciones = append(direcciones, "/x?"+n+"="+valor, "/x?a=1&"+n+"="+valor+"&b=2", "/x?volver=%2Fy%3F"+n+"%3D"+valor,
			"/x?volver=%252Fy%253F"+n+"%253D"+valor)
	}
	for _, p := range secretos.Por("jighub").Prefijos {
		direcciones = append(direcciones, "/x?q="+p+valor[:8], "/x/"+p+valor[:8])
	}
	for _, d := range direcciones {
		if sale := proxy.ReplaceAllString(d, "${1}***"); strings.Contains(sale, valor[:8]) {
			t.Errorf("el proxy anota %s como %s", d, sale)
		}
	}
	// Los trozos de ruta que reconoce el registro (las palabras de su expresión) también están en la del proxy.
	for _, trozo := range regexp.MustCompile(`[a-z_]{4,}`).FindAllString(secretPath.String(), -1) {
		if !strings.Contains(m[1], trozo) {
			t.Errorf("el registro tapa lo que sigue a /%s/ y el ejemplo no", trozo)
		}
	}
	if limpia := "/equipo/jig/tronco?agente=ana&tema=oscuro"; proxy.ReplaceAllString(limpia, "${1}***") != limpia {
		t.Error("el proxy tapa una dirección sin secretos")
	}

	if !strings.Contains(leido("deploy/helm/jighub/values.yaml"), `nginx.ingress.kubernetes.io/enable-access-log: "false"`) {
		t.Error("el Ingress de Helm deja que ingress-nginx anote las direcciones de jighub")
	}
}
