package config

// Para avisar de un nombre mal escrito hace falta saber cuáles se leen. TestNombresConocidos falla si el código, un guion, un
// compose o una prueba lee una variable que no esté aquí: al añadirla, se apunta en la lista que le toca.

import (
	"cmp"
	"regexp"
	"slices"
	"strings"
)

// delServidor son exactamente las que nombra el código del servidor y sus órdenes; de ellas salen las sugerencias.
var delServidor = strings.Fields(`
JIGHUB_ABUSE_CONTACT JIGHUB_ACCESS_CODES_PER_DAY JIGHUB_ADDR JIGHUB_AGENTS_PER_DAY JIGHUB_AGENTS_PER_PERSON
JIGHUB_ALERT_EMAIL JIGHUB_ALERT_WEBHOOK_URL JIGHUB_ANALYSIS_UPLOADS_PER_HOUR JIGHUB_ANON_REPORTS_PER_HOUR
JIGHUB_API_ORG_PER_MINUTE JIGHUB_BACKUP_REQUEST_FILE JIGHUB_BACKUP_STATUS_DIR JIGHUB_BASE_URL JIGHUB_BILLING JIGHUB_BIND
JIGHUB_CLIENT_IP_HEADER JIGHUB_CODE_JOBS JIGHUB_CODE_JOBS_PER_ACCOUNT JIGHUB_CODE_JOB_SECONDS JIGHUB_CODE_SEARCH
JIGHUB_DATABASE_URL JIGHUB_DATA_DIR JIGHUB_DB_MAX_CONNS JIGHUB_DEV JIGHUB_DIFF_COLOR JIGHUB_DISK_FULL_FILE
JIGHUB_DOWNLOAD_MAX_MB JIGHUB_DRAIN_TIMEOUT JIGHUB_FOTO_SUBIDA JIGHUB_FREE_ORGS_PER_PERSON JIGHUB_GITHUB_CLIENT_ID
JIGHUB_GITHUB_CLIENT_SECRET JIGHUB_GIT_MAX_MB JIGHUB_GIT_PUSH_MIRROR JIGHUB_GIT_ROOT JIGHUB_GIT_SOCKET
JIGHUB_GOOGLE_CLIENT_ID JIGHUB_GOOGLE_CLIENT_SECRET JIGHUB_HEARTBEAT_URL JIGHUB_HEAVY_MEMORY_MB
JIGHUB_IMG_PER_HOST_PER_MINUTE JIGHUB_IMPORT_ALLOW_HTTP JIGHUB_IMPORT_ALLOW_PRIVATE JIGHUB_IMPORT_DIR
JIGHUB_IMPORT_MAX_MB JIGHUB_INCIDENT_NOTES_PER_DAY JIGHUB_INCIDENT_NOTES_PER_HOUR JIGHUB_ISSUE_IMAGES JIGHUB_JH
JIGHUB_JIGD_AUDIENCE JIGHUB_JIGD_CA_FILE JIGHUB_JIGD_PUBLIC_URL JIGHUB_JIGD_SOCKET JIGHUB_JIGD_URL JIGHUB_LABELS_PER_DAY
JIGHUB_LABELS_PER_HOUR JIGHUB_LANDING_JIG JIGHUB_LAND_MAX_MB JIGHUB_LEGAL_ADDRESS JIGHUB_LEGAL_LAW JIGHUB_LEGAL_OWNER
JIGHUB_LOG_FORMAT JIGHUB_MAIL_DAILY_LIMIT JIGHUB_MAIL_GROUP_MINUTES JIGHUB_MAIL_RESERVE JIGHUB_MAX_ACCOUNTS
JIGHUB_MAX_DOWNLOADS JIGHUB_MAX_FILES JIGHUB_MAX_IMPORTS JIGHUB_MAX_INDEXING JIGHUB_MAX_RELEASE_BUILDS
JIGHUB_MENTIONS_PER_COMMENT JIGHUB_MERGED_FREE_MB JIGHUB_METRICS_TOKEN JIGHUB_MIGRATE JIGHUB_MODE JIGHUB_NOTICES_PER_DAY
JIGHUB_OAUTH_DYNAMIC_REGISTRATION JIGHUB_OPEN_ORG_CREATION JIGHUB_ORG_AGENTS_PER_MINUTE JIGHUB_ORG_NAME JIGHUB_ORG_SLUG
JIGHUB_ORG_VISIBILITY JIGHUB_OSV JIGHUB_OSV_DB_MAX_MB JIGHUB_OSV_MAX_MB JIGHUB_OSV_URL JIGHUB_OWNER_STORAGE_MB
JIGHUB_PINTOR JIGHUB_POLL_EVERY JIGHUB_PROJECTS_PER_DAY JIGHUB_PROJECT_CREATION JIGHUB_PROJECT_QUOTA_MB
JIGHUB_PROPOSAL_MAX_FILES JIGHUB_PROPOSAL_MAX_FILE_KB JIGHUB_PROPOSAL_MAX_MB JIGHUB_PURGA JIGHUB_PUSH JIGHUB_REGEX
JIGHUB_REQUIRE_DPOP JIGHUB_SEARCH_INDEX_MB JIGHUB_SEARCH_INDEX_TOTAL_MB JIGHUB_SEARCH_VISITOR_QUEUE
JIGHUB_SEARCH_VISITOR_SECONDS JIGHUB_SEARCH_VISITOR_WAIT_SECONDS JIGHUB_SECRET_KEY JIGHUB_SECRET_KEY_ANTERIOR
JIGHUB_SECRET_KEY_NUEVA JIGHUB_SECURITY_CONTACT JIGHUB_SIGNUP JIGHUB_SIGNUPS_PER_DAY JIGHUB_SIGNUP_BLOCKED_DOMAINS
JIGHUB_SIGNUP_DOMAINS JIGHUB_SITES_DOMAIN JIGHUB_SMTP_ADDR JIGHUB_SMTP_FROM JIGHUB_SMTP_PASS JIGHUB_SMTP_USER
JIGHUB_SPOOL_DIR JIGHUB_SSH_HOST JIGHUB_SSH_KEY JIGHUB_SSH_KNOWN JIGHUB_SSH_PINNED JIGHUB_SSO_ALLOW_PRIVATE
JIGHUB_STORAGE_TOTAL_MB JIGHUB_SYMBOLS_MAX_MB JIGHUB_SYNC_ALL_PROJECTS JIGHUB_TRAFFIC JIGHUB_TRUSTED_PROXIES
JIGHUB_UPDATE_CHECK_URL JIGHUB_WEBHOOKS_ALLOW_PRIVATE JIGHUB_WEBHOOK_PER_DAY JIGHUB_WEBHOOK_PER_HOST_PER_MINUTE
`)

// ajenas son las que jighub no lee y es normal tener puestas: las de jh, compose, los guiones de deploy/ y scripts/ y las
// pruebas.
var ajenas = strings.Fields(`
JIGHUB_A11Y_DUMP JIGHUB_APP_DB_PASSWORD JIGHUB_ARBOL JIGHUB_BATERIA JIGHUB_CONSULTAS JIGHUB_DATA JIGHUB_DEPLOY_ENV
JIGHUB_DEPLOY_TOKEN JIGHUB_DEPLOY_TX JIGHUB_DEPLOY_URL JIGHUB_DESCARGAS JIGHUB_E2E_JIG JIGHUB_E2E_JIGD JIGHUB_E2E_S3
JIGHUB_E2E_S3_KEY JIGHUB_E2E_S3_SECRET JIGHUB_EN_RUNNER JIGHUB_EXPLAIN JIGHUB_GATEWAY JIGHUB_GOFLAGS JIGHUB_HERRAMIENTAS
JIGHUB_HILOS JIGHUB_IMAGE JIGHUB_JIG_DIR JIGHUB_LOCAL_AUTHORIZATION JIGHUB_MEDIR JIGHUB_MEDIR_ESCALA JIGHUB_MEDIR_PINTOR
JIGHUB_MIN_LIBRE_GB JIGHUB_MOTOR JIGHUB_MUESTRAS JIGHUB_OTRA_VEZ JIGHUB_OWNER JIGHUB_PAQUETES JIGHUB_PARTES JIGHUB_PATH
JIGHUB_PG_CARPETA JIGHUB_PG_PUERTO JIGHUB_PG_WAL JIGHUB_PLAZO JIGHUB_PORT JIGHUB_PRUEBAS JIGHUB_PRUEBA_DE_ARRANQUE
JIGHUB_PRUEBA_OVERLAY JIGHUB_PRUEBA_PID JIGHUB_PRUEBA_TMP JIGHUB_SIN_DOCKER JIGHUB_SUBNET JIGHUB_TEST_DATABASE_URL
JIGHUB_TEST_SUPERUSUARIO JIGHUB_TMP JIGHUB_TOKEN JIGHUB_URL JIGHUB_VERSION JIGHUB_VERSION_ARBOL JIGHUB_VOLCAR
`)

// Desconocida es una variable JIGHUB_ puesta que nada lee. Parecida es la del servidor a la que más se parece, o vacía.
type Desconocida struct{ Nombre, Parecida string }

// Las que ponen solos Kubernetes y los enlaces de Docker en los contenedores que están junto a un servicio «jighub…».
var deEnlace = regexp.MustCompile(`_(SERVICE_HOST|SERVICE_PORT(_[A-Z0-9_]+)?|PORT_[0-9]+_(TCP|UDP|SCTP)(_(ADDR|PORT|PROTO))?)$`)

const prefijo = "JIGHUB_"

// Desconocidas son las variables JIGHUB_ del entorno que nada lee, por orden. Devuelve solo nombres, nunca valores.
func Desconocidas(entorno []string) []Desconocida {
	var out []Desconocida
	for _, e := range entorno {
		nombre, valor, _ := strings.Cut(e, "=")
		if len(nombre) < len(prefijo) || !strings.EqualFold(nombre[:len(prefijo)], prefijo) ||
			slices.Contains(delServidor, nombre) || slices.Contains(ajenas, nombre) || deEnlace.MatchString(nombre) ||
			strings.HasSuffix(nombre, "_PORT") && (strings.HasPrefix(valor, "tcp://") || strings.HasPrefix(valor, "udp://")) {
			continue
		}
		n := soloNombre(nombre)
		out = append(out, Desconocida{Nombre: n, Parecida: parecida(n)})
	}
	slices.SortFunc(out, func(a, b Desconocida) int { return cmp.Compare(a.Nombre, b.Nombre) })
	return out
}

// soloNombre corta lo que no parece un nombre: en una línea mal escrita («NOMBRE: clave==») el valor queda pegado delante del
// primer «=».
func soloNombre(n string) string {
	const largo, resto = 40, 24
	fin := strings.IndexFunc(n, func(r rune) bool {
		return r != '_' && (r < 'A' || r > 'Z') && (r < 'a' || r > 'z') && (r < '0' || r > '9')
	})
	if fin >= 0 {
		n = n[:fin]
	}
	if len(n) > largo {
		return n[:resto] + "…"
	}
	if fin >= 0 {
		return n + "…"
	}
	return n
}

// parecida es la variable del servidor que se escribe casi igual, sin contar los guiones bajos ni las mayúsculas.
func parecida(nombre string) string {
	junto := func(s string) string { return strings.ReplaceAll(strings.ToUpper(s[len(prefijo):]), "_", "") }
	a := junto(strings.TrimSuffix(nombre, "…"))
	tope := 2
	if len(a) < 6 {
		tope = 1
	}
	mejor, menor := "", tope+1
	for _, c := range delServidor {
		b := junto(c)
		d := distancia(a, b)
		// Una palabra de más o de menos al final (PASSWORD por PASS).
		if min(len(a), len(b)) >= 6 && max(len(a), len(b))-min(len(a), len(b)) <= 4 && (strings.HasPrefix(a, b) || strings.HasPrefix(b, a)) {
			d = min(d, tope)
		}
		if d < menor {
			mejor, menor = c, d
		}
	}
	return mejor
}

// distancia cuenta las letras que sobran, faltan, cambian o están cruzadas con la de al lado.
func distancia(a, b string) int {
	var dos []int
	antes := make([]int, len(b)+1)
	for j := range antes {
		antes[j] = j
	}
	for i := 1; i <= len(a); i++ {
		fila := make([]int, len(b)+1)
		fila[0] = i
		for j := 1; j <= len(b); j++ {
			cambia := 1
			if a[i-1] == b[j-1] {
				cambia = 0
			}
			fila[j] = min(antes[j]+1, fila[j-1]+1, antes[j-1]+cambia)
			if i > 1 && j > 1 && a[i-1] == b[j-2] && a[i-2] == b[j-1] {
				fila[j] = min(fila[j], dos[j-2]+1)
			}
		}
		dos, antes = antes, fila
	}
	return antes[len(b)]
}
