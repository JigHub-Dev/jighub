package config_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// Las formas de instalar y dónde se documenta cada ajuste.
const (
	enCompose = 1 << iota // docker-compose.yml, servicio jighub
	enCoolify             // deploy/coolify/docker-compose.yml, servicio jighub
	enHelm                // values.yaml o la plantilla del chart
	enEjemplo             // .env.example, la referencia de todos los ajustes
	enUbuntu              // las listas de ajustes que jighub-servidor.sh guarda en el respaldo y repone

	enNinguna     = enCompose | enCoolify | enHelm | enEjemplo | enUbuntu
	enContenedor  = enCompose | enCoolify | enHelm
	enEmpaquetado = enContenedor | enUbuntu
)

// Lo que una variable no tiene que estar, y por qué. Una variable nueva no va aquí salvo que de verdad no sea de quien instala.
var exentas = map[string]struct {
	donde  int
	porQue string
}{
	// Internas: las pone jighub para sus propios procesos, o las usa una sola orden.
	"JIGHUB_PINTOR":           {enNinguna, "la pone jighub a sus procesos de pintar"},
	"JIGHUB_SSH_HOST":         {enNinguna, "la pone jighub al git aislado"},
	"JIGHUB_SSH_KEY":          {enNinguna, "la pone jighub al git aislado"},
	"JIGHUB_SSH_KNOWN":        {enNinguna, "la pone jighub al git aislado"},
	"JIGHUB_SSH_PINNED":       {enNinguna, "la pone jighub al git aislado"},
	"JIGHUB_SECRET_KEY_NUEVA": {enNinguna, "argumento de «jighub admin rotar-secreto»"},
	"JIGHUB_GIT_ROOT":         {enNinguna, "la pone la unidad del servicio de git aislado (Ubuntu)"},
	"JIGHUB_GIT_MAX_MB":       {enNinguna, "la pone la unidad del servicio de git aislado (Ubuntu)"},
	"JIGHUB_BIND":             {enCoolify | enHelm | enEjemplo | enUbuntu, "puerto publicado del compose; jighub no la usa"},
	// Las fija cada empaquetado (imagen o unidad).
	"JIGHUB_ADDR":       {enEmpaquetado, "la fija la imagen o la unidad"},
	"JIGHUB_DATA_DIR":   {enEmpaquetado, "la fija la imagen o la instalación"},
	"JIGHUB_SPOOL_DIR":  {enEmpaquetado, "por omisión, dentro del volumen de datos"},
	"JIGHUB_DEV":        {enEmpaquetado, "solo para desarrollar"},
	"JIGHUB_GIT_SOCKET": {enContenedor | enUbuntu, "solo Ubuntu tiene el git aislado y lo pone su unidad"},
	// Cómo llegar a jigd y a la base: en cada forma sale de la instalación, no de un ajuste que reponer.
	"JIGHUB_JIGD_SOCKET":          {enEmpaquetado, "con jigd por red no se usa el socket"},
	"JIGHUB_JIGD_CA_FILE":         {enEmpaquetado, "solo con un jigd de fuera con certificado propio"},
	"JIGHUB_JIGD_URL":             {enUbuntu, "la escribe la instalación"},
	"JIGHUB_JIGD_AUDIENCE":        {enUbuntu, "la escribe «jigd abrir»"},
	"JIGHUB_BASE_URL":             {enUbuntu, "sale del dominio, que va aparte en ajustes.env"},
	"JIGHUB_DATABASE_URL":         {enUbuntu, "secreto de cada máquina"},
	"JIGHUB_SECRET_KEY":           {enUbuntu, "secreto; «recuperar» la pide aparte"},
	"JIGHUB_SECRET_KEY_ANTERIOR":  {enUbuntu, "secreto de paso mientras se rota"},
	"JIGHUB_METRICS_TOKEN":        {enUbuntu, "secreto de cada máquina"},
	"JIGHUB_SMTP_PASS":            {enUbuntu, "secreto; «comprobar-recuperacion» pide ponerlo"},
	"JIGHUB_GITHUB_CLIENT_SECRET": {enUbuntu, "secreto; «comprobar-recuperacion» pide ponerlo"},
	"JIGHUB_GOOGLE_CLIENT_SECRET": {enUbuntu, "secreto; «comprobar-recuperacion» pide ponerlo"},
	"JIGHUB_MODE":                 {enUbuntu | enHelm, "la escribe la instalación; en Helm, single por omisión"},
	"JIGHUB_DB_MAX_CONNS":         {enUbuntu, "depende de la máquina; la instalación la ajusta"},
	"JIGHUB_IMPORT_DIR":           {enUbuntu, "la escribe la instalación"},
	"JIGHUB_LAND_MAX_MB":          {enUbuntu, "la pone la instalación según el jig"},
	"JIGHUB_MAX_FILES":            {enUbuntu, "la pone la instalación según el jig"},
	"JIGHUB_BACKUP_STATUS_DIR":    {enUbuntu, "la escribe la instalación"},
	"JIGHUB_BACKUP_REQUEST_FILE":  {enUbuntu, "la escribe la instalación"},
	// El vigilante del servidor es de Ubuntu; en los contenedores los avisos los manda jighub.
	"JIGHUB_DISK_FULL_FILE": {enHelm | enUbuntu, "la pone el vigilante de Ubuntu; en Helm va por jighubEnv"},
	"JIGHUB_ALERT_EMAIL":    {enContenedor, "con ella jighub calla su correo: solo donde hay vigilante"},
}

// TestParidadDeAjustes falla si el código lee una variable JIGHUB_* que falte en alguna de las formas de instalar.
func TestParidadDeAjustes(t *testing.T) {
	leidas := variablesDelCodigo(t)
	if len(leidas) < 50 {
		t.Fatalf("solo se encontraron %d variables en el código", len(leidas))
	}
	leer := func(ruta string) string {
		b, err := os.ReadFile(filepath.Join("..", "..", filepath.FromSlash(ruta)))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	// Lo que no va en todos los árboles: si el archivo falta, no se compara con él.
	opcional := func(ruta string) (string, bool) {
		if _, err := os.Stat(filepath.Join("..", "..", filepath.FromSlash(ruta))); os.IsNotExist(err) {
			t.Logf("este árbol no trae %s", ruta)
			return "", false
		}
		return leer(ruta), true
	}
	guion, hayGuion := opcional("deploy/linux/jighub-servidor.sh")
	var enListas []string
	for _, m := range regexp.MustCompile(`(?ms)^AJUSTES_(?:APLICAR|ANOTAR|SECRETOS)\+?=\((.*?)\)`).FindAllStringSubmatch(guion, -1) {
		enListas = append(enListas, strings.Fields(m[1])...)
	}
	var viajan []string // las que salen de la máquina con el respaldo
	for _, m := range regexp.MustCompile(`(?ms)^AJUSTES_(?:APLICAR|ANOTAR)\+?=\((.*?)\)`).FindAllStringSubmatch(guion, -1) {
		viajan = append(viajan, strings.Fields(m[1])...)
	}
	textos := map[int]struct{ nombre, texto string }{
		enCompose: {"docker-compose.yml", servicio(t, leer("docker-compose.yml"), "jighub")},
		enCoolify: {"deploy/coolify/docker-compose.yml", servicio(t, leer("deploy/coolify/docker-compose.yml"), "jighub")},
		enHelm:    {"deploy/helm/jighub (values.yaml o templates/jighub.yaml)", leer("deploy/helm/jighub/values.yaml") + leer("deploy/helm/jighub/templates/jighub.yaml")},
		enEjemplo: {".env.example", leer(".env.example")},
		enUbuntu:  {"las listas AJUSTES_* de deploy/linux/jighub-servidor.sh", strings.Join(enListas, "\n")},
	}
	if !hayGuion {
		delete(textos, enUbuntu)
	}
	for _, v := range leidas {
		palabra := regexp.MustCompile(`\b` + v + `\b`)
		for _, forma := range slices.Sorted(maps.Keys(textos)) {
			if exentas[v].donde&forma == 0 && !palabra.MatchString(textos[forma].texto) {
				t.Errorf("%s falta en %s", v, textos[forma].nombre)
			}
		}
	}
	for v := range exentas {
		if v != "JIGHUB_BIND" && !slices.Contains(leidas, v) {
			t.Errorf("%s está exenta y el código ya no la lee", v)
		}
	}
	secreta := regexp.MustCompile(`SECRET|PASS\b|TOKEN|KEY\b|ALERT_WEBHOOK|HEARTBEAT|DATABASE_URL`)
	for _, v := range viajan {
		if secreta.MatchString(v) {
			t.Errorf("%s es secreta y está en una lista que sale con el respaldo: va en AJUSTES_SECRETOS", v)
		}
	}

	// Los interruptores de funciones salen además en la tabla de la guía.
	if guia, hayGuia := opcional("docs/DESPLIEGUE.md"); hayGuia {
		_, tabla, ok := strings.Cut(guia, "## Qué hay en cada forma de instalar")
		if !ok {
			t.Fatal("docs/DESPLIEGUE.md no tiene «Qué hay en cada forma de instalar»")
		}
		tabla, _, _ = strings.Cut(tabla, "\n## ")
		config := leer("internal/config/config.go")
		interruptor := regexp.MustCompile(`getBool\("(JIGHUB_[A-Z0-9_]+)"|\{"(JIGHUB_[A-Z0-9_]+)", &c\.`)
		for _, m := range interruptor.FindAllStringSubmatch(config, -1) {
			v := m[1] + m[2]
			if v == "JIGHUB_DEV" {
				continue
			}
			if !strings.Contains(tabla, v) {
				t.Errorf("%s falta en la tabla «Qué hay en cada forma de instalar» de docs/DESPLIEGUE.md", v)
			}
		}
	}

	// El chart no admite en jighubEnv lo que ya pone: su lista tiene que estar completa.
	plantilla := leer("deploy/helm/jighub/templates/jighub.yaml")
	web, _, _ := strings.Cut(plantilla, "- name: jigd\n")
	propias := regexp.MustCompile(`\$propias := list ([^}]*)\}`).FindStringSubmatch(web)
	if propias == nil {
		t.Fatal("la plantilla no declara $propias")
	}
	for _, m := range regexp.MustCompile(`name: (JIGHUB_[A-Z0-9_]+)`).FindAllStringSubmatch(web, -1) {
		if !strings.Contains(propias[1], `"`+m[1]+`"`) {
			t.Errorf("la plantilla pone %s y no está en $propias", m[1])
		}
	}
}

// variablesDelCodigo son las cadenas «JIGHUB_…» del código que corre en el servidor (no las pruebas ni los clientes).
func variablesDelCodigo(t *testing.T) []string {
	t.Helper()
	nombre := regexp.MustCompile(`^JIGHUB_[A-Z0-9_]*[A-Z0-9]$`)
	vistas := map[string]bool{}
	for _, raiz := range []string{"cmd", "internal"} {
		err := filepath.WalkDir(filepath.Join("..", "..", raiz), func(ruta string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				if n := d.Name(); n == "terminal" || n == "jigdtest" || n == "dbtest" {
					return fs.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(ruta, ".go") || strings.HasSuffix(ruta, "_test.go") || strings.HasSuffix(ruta, "_templ.go") {
				return nil
			}
			f, err := parser.ParseFile(token.NewFileSet(), ruta, nil, 0)
			if err != nil {
				return err
			}
			ast.Inspect(f, func(n ast.Node) bool {
				lit, ok := n.(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING {
					return true
				}
				if s, err := strconv.Unquote(lit.Value); err == nil && nombre.MatchString(s) {
					vistas[s] = true
				}
				return true
			})
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return slices.Sorted(maps.Keys(vistas))
}

// servicio es el bloque de un servicio de un compose.
func servicio(t *testing.T, compose, nombre string) string {
	t.Helper()
	_, resto, ok := strings.Cut(compose, "\n  "+nombre+":\n")
	if !ok {
		t.Fatalf("el compose no tiene el servicio %s", nombre)
	}
	if fin := regexp.MustCompile(`(?m)^  [a-z]`).FindStringIndex(resto); fin != nil {
		resto = resto[:fin[0]]
	}
	return resto
}
