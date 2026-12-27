// Package config lee la configuración de jighub desde variables de entorno.
package config

import (
	"errors"
	"fmt"
	"maps"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"jighub/internal/sites"
)

// Mode es la forma en que corre esta instalación.
type Mode string

const (
	// ModeSingle atiende a una sola empresa (el instalable y nuestra primera instalación).
	ModeSingle Mode = "single"
	// ModeCloud añade la capa multi-cliente: RLS por organización, planes y cuotas (requisitos en cloud.go).
	ModeCloud Mode = "cloud"
)

// Config reúne todo lo que el binario necesita para arrancar.
type Config struct {
	Mode        Mode
	Addr        string
	BaseURL     string // origen público, por ejemplo http://localhost:8080; fija el Relying Party de las passkeys
	DatabaseURL string
	JigdSocket  string
	// Transporte de red hacia jigd (P5). Con JigdURL vacío se usa el socket Unix.
	JigdURL       string // JIGHUB_JIGD_URL: dónde se conecta (https://jigd.ejemplo.com, o http://127.0.0.1:7080 tras un proxy que termina TLS)
	JigdPublicURL string // JIGHUB_JIGD_PUBLIC_URL: el `public_url` de jigd (htu de DPoP); por defecto JigdURL
	JigdCAFile    string // JIGHUB_JIGD_CA_FILE: CA o certificado propio de un jigd sin certificado público
	DataDir       string // archivos locales de jighub (claves)
	// SpoolDir es donde esperan los cuerpos grandes mientras llegan (tope.Receive); en disco de verdad.
	SpoolDir string
	Dev      bool // cookies sin Secure y plantillas con avisos
	// IssueImages (JIGHUB_ISSUE_IMAGES, apagado) deja pegar, arrastrar o elegir imágenes en la descripción y los comentarios de
	// issues (docs/diseno/IMAGENES-EN-ISSUES.md). Apagado, lo ya guardado se sigue leyendo por la web, la API y MCP.
	IssueImages bool
	// PhotoUpload (JIGHUB_FOTO_SUBIDA, apagado) deja subir foto de perfil. Sin él salen las iniciales y solo se puede quitar.
	PhotoUpload bool
	// Push (JIGHUB_PUSH, apagado) activa los avisos en el teléfono (Web Push). El contenido pasa cifrado por Google, Mozilla,
	// Apple o Microsoft.
	Push bool
	// DiffColor (JIGHUB_DIFF_COLOR, apagado) colorea la sintaxis en la vista de cambios. Apagado no se pide ni se calcula.
	DiffColor bool
	// Regex (JIGHUB_REGEX, apagado) admite expresiones regulares en las búsquedas de código y de la historia. Se enciende cuando
	// se haya medido su memoria con los límites de la instalación.
	Regex bool
	// CodeSearch (JIGHUB_CODE_SEARCH) es quién contesta las búsquedas de código: «postgres» (de fábrica), «compare» (PostgreSQL,
	// y aparte se compara con el buscador del motor) o «engine» (el del motor, y PostgreSQL cuando no puede).
	CodeSearch string
	PollEvery  time.Duration
	// DrainTimeout (JIGHUB_DRAIN_TIMEOUT, 30s) es lo que se espera, al apagarse, a las peticiones y trabajos en curso.
	DrainTimeout time.Duration
	OrgSlug      string // organización de esta instalación (modo single)
	OrgName      string
	// OrgPublic (JIGHUB_ORG_VISIBILITY=public|private, por defecto private) decide si la organización de la instalación nace pública.
	// Solo vale al crearla: después se cambia en su presentación.
	OrgPublic bool
	SyncAll   bool // registrar como proyectos todos los que jigd conoce

	// Cuentas y tokens (ver docs/CUENTAS-Y-PERMISOS.md).
	SecretKey string // JIGHUB_SECRET_KEY: 32 bytes en base64 que cifran las claves de firma; vacío = archivo en DataDir
	// JIGHUB_SECRET_KEY_ANTERIOR: la clave que se está cambiando; sigue abriendo y verificando hasta quitarla.
	SecretKeyAnterior string
	JigdAudiences     []string // JIGHUB_JIGD_AUDIENCE: los `aud` que jighub emite hacia jigd (separados por comas)
	RequireDPoP       bool     // JIGHUB_REQUIRE_DPOP: exige DPoP en el intercambio de tokens
	// OAuthDynamic (JIGHUB_OAUTH_DYNAMIC_REGISTRATION) abre o cierra el registro dinámico de clientes OAuth. nil (sin la
	// variable) deja la decisión al interruptor de /admin, que empieza cerrado.
	OAuthDynamic *bool
	Signup       string // JIGHUB_SIGNUP: invite (por defecto), open o closed
	// LandingJig (JIGHUB_LANDING_JIG) enseña en la portada de la nube cómo usar jig desde la propia máquina. Solo con jigd
	// abierto por la red y el instalador publicado en /install.sh; si no, la portada prometería algo que no funciona.
	LandingJig bool
	// ProjectCreation (JIGHUB_PROJECT_CREATION): all (por defecto) o admin. Con admin solo la administración de la instalación
	// hace llegar código y acciones a jig (internal/authz/codigo.go).
	ProjectCreation string
	// AgentsPerPerson (JIGHUB_AGENTS_PER_PERSON) es cuántos agentes activos propios puede tener cada persona (la
	// administración está exenta y puede subírselo a una desde /admin/cuentas). Por defecto 50 en `cloud` y sin tope en
	// `single`. 0: sin tope.
	AgentsPerPerson int
	// AgentsPerDay (JIGHUB_AGENTS_PER_DAY) es cuántos agentes puede crear cada persona en 24 horas, propios y de organizaciones
	// (la administración está exenta; desactivar o quitar no devuelve el cupo). Por defecto 50 en `cloud` y sin tope en
	// `single`. 0: sin tope.
	AgentsPerDay int
	// MentionsPerComment (JIGHUB_MENTIONS_PER_COMMENT) y NoticesPerDay (JIGHUB_NOTICES_PER_DAY) son los topes de avisos a
	// personas con las que no se trabaja: por comentario y por cuenta en 24 horas (quienes trabajan juntos, holgado); 0, sin tope.
	MentionsPerComment int
	NoticesPerDay      int
	// LabelsPerHour y LabelsPerDay (JIGHUB_LABELS_PER_HOUR, JIGHUB_LABELS_PER_DAY) son las etiquetas que cada cuenta puede
	// poner y quitar. Por defecto 300 y 1500 en `cloud` y sin tope en `single`. 0: sin tope.
	LabelsPerHour, LabelsPerDay int
	// NotesPerHour y NotesPerDay (JIGHUB_INCIDENT_NOTES_PER_HOUR, JIGHUB_INCIDENT_NOTES_PER_DAY) son las notas de incidente
	// de cada cuenta sin rol, por diez con rol; cuentan junto a los comentarios. Por defecto 60 y 300 en `cloud` y sin tope en
	// `single`. 0: sin tope.
	NotesPerHour, NotesPerDay int
	// MaxAccounts (JIGHUB_MAX_ACCOUNTS) es el tope de cuentas de personas para el registro abierto; 0, sin tope.
	MaxAccounts int
	// SignupsPerDay (JIGHUB_SIGNUPS_PER_DAY) es el tope de altas por cuenta propia en 24 h para toda la instalación, además del
	// total. Por defecto 50 en `cloud` y sin tope en `single`. 0: sin tope.
	SignupsPerDay int
	// DiskFullFile (JIGHUB_DISK_FULL_FILE) es el archivo cuya existencia dice que el disco está casi lleno; vacío, sin freno.
	DiskFullFile string
	SMTP         bool // hay correo saliente (JIGHUB_SMTP_ADDR y JIGHUB_SMTP_FROM; los lee internal/notify)
	// SignupBlockedDomains (JIGHUB_SIGNUP_BLOCKED_DOMAINS) amplía la lista embebida de dominios de correo de usar y tirar.
	SignupBlockedDomains []string
	// SignupDomains (JIGHUB_SIGNUP_DOMAINS), si no está vacío, son los únicos dominios de correo que abren una cuenta por su
	// cuenta; las invitaciones de quien administra, SSO y SCIM no lo miran.
	SignupDomains []string
	// AccessCodesPerDay (JIGHUB_ACCESS_CODES_PER_DAY) es el techo de peticiones de códigos por correo (alta y
	// recuperación) en 24 h para toda la instalación: deja margen en el cupo de envío a los avisos de seguridad. 0: sin
	// techo. Por defecto 40 en cloud y sin techo en la instalación propia.
	AccessCodesPerDay int
	// OwnerStorageMB (JIGHUB_OWNER_STORAGE_MB) es el tope de espacio por dueño en MiB: código e historia de sus proyectos más los
	// adjuntos de sus versiones (internal/espacio). En `cloud` es el del plan gratis (por defecto 5120); en `single`, el de cada
	// dueño de la instalación (por defecto sin tope). 0: sin tope.
	OwnerStorageMB int64
	// MergedFreeMB (JIGHUB_MERGED_FREE_MB) es cuánto, en MiB y por dueño, pueden dejar de contar en su espacio los archivos que
	// entraron con propuestas unidas. Por defecto 100. 0: lo unido sigue contando entero.
	MergedFreeMB int64
	// StorageTotalMB (JIGHUB_STORAGE_TOTAL_MB) es el tope, en MiB, de todo el contenido de la instalación junto: proyectos en jig,
	// archivos de jighub y copias de proyectos borrados. No incluye el sistema, PostgreSQL ni los respaldos, que necesitan el resto
	// del disco (con copia local, unas tres veces este número). Por defecto 30720 en `cloud` (Despliegue lo calcula con el disco real) y sin tope en
	// `single`. 0: sin tope.
	StorageTotalMB int64
	// ProjectQuotaMB (JIGHUB_PROJECT_QUOTA_MB) es el tope, en MiB, con el que nace cada proyecto en jig (lo pone el instalador en
	// su configuración). jighub repone ese al dejar de repartir los suyos. 0: sin tope.
	ProjectQuotaMB int64
	// ProjectsPerDay (JIGHUB_PROJECTS_PER_DAY) es cuántos proyectos puede crear, importar o derivar cada persona en 24 horas (los de
	// sus agentes cuentan; la administración está exenta). Por defecto 10 en `cloud` y sin tope en `single`. 0: sin tope.
	ProjectsPerDay int
	// AnonReportsPerHour (JIGHUB_ANON_REPORTS_PER_HOUR) es cuántos reportes sin cuenta admite cada dirección por hora en
	// /reportar; 0: sin tope.
	AnonReportsPerHour int
	// AnalysisUploadsPerHour (JIGHUB_ANALYSIS_UPLOADS_PER_HOUR) es cuántos informes de análisis (SARIF y cobertura) admite
	// cada proyecto por hora. Por defecto 60 en `cloud` y sin tope en `single`. 0: sin tope.
	AnalysisUploadsPerHour int
	// FreeOrgsPerPerson (JIGHUB_FREE_ORGS_PER_PERSON, solo cloud) es cuántas organizaciones gratis puede crear cada persona
	// además de su espacio personal; 0: sin límite. Por defecto 1.
	FreeOrgsPerPerson int
	GitHub            OAuthApp // JIGHUB_GITHUB_CLIENT_ID / _SECRET
	Google            OAuthApp // JIGHUB_GOOGLE_CLIENT_ID / _SECRET
	OpenOrgs          bool     // JIGHUB_OPEN_ORG_CREATION: cualquier persona crea organizaciones (modo cloud)
	Billing           string   // JIGHUB_BILLING: proveedor de facturación; solo existe «sim» (modo de prueba, no cobra nada)
	// Purge es qué hace con lo borrado (DECISIONES D25). JIGHUB_PURGA: «contar» (por defecto: no elimina nada, solo anota lo que
	// eliminaría, tampoco al arrancar sobre un respaldo restaurado) o «borrar».
	Purge string
	// Topes contra usar jighub para golpear a terceros; 0, sin tope (lo normal en single).
	// ImagesPerHostPerMinute (JIGHUB_IMG_PER_HOST_PER_MINUTE, 120 en cloud): descargas del proxy de imágenes por dominio.
	// WebhooksPerHostPerMinute (JIGHUB_WEBHOOK_PER_HOST_PER_MINUTE, 60 en cloud): entregas por destino.
	// WebhooksPerDay (JIGHUB_WEBHOOK_PER_DAY, 2000 en cloud): intentos de entrega al día por dueño de organizaciones.
	ImagesPerHostPerMinute, WebhooksPerHostPerMinute, WebhooksPerDay int
	// WebhooksAllowPrivate (JIGHUB_WEBHOOKS_ALLOW_PRIVATE) deja que los webhooks apunten a http y a redes privadas (instalaciones internas; en modo dev ya vale).
	WebhooksAllowPrivate bool
	// SSOAllowPrivate (JIGHUB_SSO_ALLOW_PRIVATE) deja que el proveedor de inicio de sesión único de una organización esté en
	// http o en una red privada (un Keycloak interno; en modo dev ya vale). Sin él solo se admiten proveedores públicos con https.
	SSOAllowPrivate bool

	// Carpeta de trabajo de jighub y la red a la que puede salir su git (envíos a repositorios externos, docs/ESPEJO-SALIENTE.md).
	ImportDir          string // JIGHUB_IMPORT_DIR: carpeta de trabajo (por defecto <data>/importaciones)
	ImportMaxMB        int64  // JIGHUB_IMPORT_MAX_MB: tope de la historia que se envía a un repositorio externo, en MB (0, el del envío)
	LandMaxMB          int64  // JIGHUB_LAND_MAX_MB: el [intake] land_max_mb que el despliegue pone en jigd.toml (0, no se sabe)
	MaxFiles           int64  // JIGHUB_MAX_FILES: el [quota] files_per_project que el despliegue pone en jigd.toml (0, no se sabe)
	ImportAllowHTTP    bool   // JIGHUB_IMPORT_ALLOW_HTTP: admite direcciones http:// (sin cifrar)
	ImportAllowPrivate bool   // JIGHUB_IMPORT_ALLOW_PRIVATE: admite orígenes y destinos en la red interna (un GitLab de la empresa)
	GitSocket          string // JIGHUB_GIT_SOCKET: servicio que corre git como otro usuario; en cloud, sin él no salen los envíos
	// Topes de lo pesado, por proceso (docs/ACTUALIZAR.md «Topes»): un servidor pequeño no puede hacerlo todo a la vez.
	// Un interruptor por función (on | off), cada uno cierra solo lo suyo. El de envío a git, sin valor, va on en una empresa y off
	// en la nube; el de migrar va on en las dos.
	GitPushMirror bool // JIGHUB_GIT_PUSH_MIRROR: envío del tronco a un repositorio externo
	Migrate       bool // JIGHUB_MIGRATE: migrar desde GitHub o GitLab
	MaxImports    int  // JIGHUB_MAX_IMPORTS: migraciones a la vez (3)
	MaxIndexing   int  // JIGHUB_MAX_INDEXING: proyectos indexándose a la vez para la búsqueda (1)
	// Fallos conocidos en dependencias (internal/deps/osv): se descarga entera la base pública de OSV; no se envía nada.
	OSV      bool   // JIGHUB_OSV: on (por defecto) u off; con off no se descarga nada
	Traffic  bool   // JIGHUB_TRAFFIC: on (por defecto) u off; con off no se anota ninguna visita (internal/trafico)
	OSVURL   string // JIGHUB_OSV_URL: de dónde se descarga <url>/<ecosistema>/all.zip
	OSVMaxMB int64  // JIGHUB_OSV_MAX_MB: tope de cada descarga y de lo que ocupan sus tablas, en MB (1024)
	// UpdateCheckURL (JIGHUB_UPDATE_CHECK_URL) es de dónde se pregunta una vez al día si hay versión nueva; vacía, apagado.
	UpdateCheckURL string
	// AlertWebhookURL (JIGHUB_ALERT_WEBHOOK_URL) recibe los avisos de la instalación (internal/salud). Suele llevar un token:
	// no se escribe en registros ni en mensajes.
	AlertWebhookURL string
	// HeartbeatURL (JIGHUB_HEARTBEAT_URL) se pide cada minuto para que un vigilante externo note que jighub dejó de latir.
	// También es un secreto.
	HeartbeatURL string
	// SearchIndexMB (JIGHUB_SEARCH_INDEX_MB) es el texto que guarda el índice de búsqueda de cada proyecto, en MB (256).
	SearchIndexMB int64
	// OSVDBMaxMB (JIGHUB_OSV_DB_MAX_MB) es cuánto pueden ocupar las tablas de OSV en la base de datos, en MB (2048).
	OSVDBMaxMB int64
	// SymbolsMaxMB (JIGHUB_SYMBOLS_MAX_MB) es el código de cada proyecto que entra al índice de símbolos, en MB (256).
	SymbolsMaxMB int64
	// SearchIndexTotalMB (JIGHUB_SEARCH_INDEX_TOTAL_MB) es el texto que guarda el índice entre todos los proyectos, en MB; al
	// llegar no se indexan proyectos nuevos. 10240 en `cloud`; 0, sin tope.
	SearchIndexTotalMB int64

	// Búsqueda de código sin sesión (docs/ACTUALIZAR.md «Topes»): lo que dura cada una en segundos (2; como mucho 10), lo que
	// hace cola antes de un 503 (5; como mucho 60) y cuántas pueden esperar turno (64).
	SearchVisitorSeconds, SearchVisitorWaitSeconds, SearchVisitorQueue int

	// Los topes de una propuesta (docs/ACTUALIZAR.md «Topes»), solo para subirlos: 0 deja el de fábrica (200 archivos, 1024 KiB
	// por archivo, 8 MiB en total). El máximo duro y lo que cabe en memoria los pone proposals.SetLimits.
	ProposalMaxFiles                 int
	ProposalMaxFileKB, ProposalMaxMB int64
	HeavyMemory                      int64 // JIGHUB_HEAVY_MEMORY_MB: memoria que se reparten los trabajos pesados, en bytes (0: calculada del límite del proceso)
	MaxReleaseBuilds                 int   // JIGHUB_MAX_RELEASE_BUILDS: versiones empaquetándose a la vez (1)
	MaxDownloads                     int   // JIGHUB_MAX_DOWNLOADS: descargas de código a la vez en toda la instalación (4; además 3 por proyecto y la cuarta parte por persona)
	DownloadMaxMB                    int64 // JIGHUB_DOWNLOAD_MAX_MB: tope de lo que pesa una descarga de código, en MB (512)
	// El freno de lo caro de Código (internal/sobrecarga); 0 deja lo calculado. JIGHUB_CODE_JOBS a la vez en toda la
	// instalación, JIGHUB_CODE_JOBS_PER_ACCOUNT por cuenta y JIGHUB_CODE_JOB_SECONDS de plazo cada una.
	CodeJobs, CodeJobsPerAccount, CodeJobSeconds int
	MailDailyLimit                               int // JIGHUB_MAIL_DAILY_LIMIT: correos al día, contando los dos procesos (60 en cloud; 0 en single: sin tope)
	// MailReserve (JIGHUB_MAIL_RESERVE) son los envíos del día que los avisos no pueden gastar, para altas, recuperación y
	// seguridad (dos quintos del tope). MailGroupMinutes (JIGHUB_MAIL_GROUP_MINUTES, 10) es la ventana que junta avisos en un
	// correo; 0, sin espera.
	MailReserve, MailGroupMinutes int
	// Seguridad web (docs/SEGURIDAD.md).
	SecurityContact string // JIGHUB_SECURITY_CONTACT: correo o URL para reportar fallos; sin él no se sirve /.well-known/security.txt
	AbuseContact    string // JIGHUB_ABUSE_CONTACT: correo o URL para denunciar abusos y pedir cosas de privacidad; sin él vale SecurityContact
	// TrustedProxies (JIGHUB_TRUSTED_PROXIES) son los proxies declarados, direcciones o redes separadas por comas: solo de
	// ellos se creen las cabeceras de reenvío. Vacío: la IP del cliente es siempre la de la conexión.
	TrustedProxies []netip.Prefix
	ClientIPHeader string // JIGHUB_CLIENT_IP_HEADER: cabecera en la que un proxy declarado pone la IP del cliente (CF-Connecting-IP); vacía: X-Forwarded-For

	// SitesDomain (JIGHUB_SITES_DOMAIN, «dominio» o «dominio:puerto») es el dominio aparte en el que se sirven los sitios web de
	// los proyectos (docs/diseno/SITIOS.md). Vacío, la función no existe. No puede compartir dominio con BaseURL.
	SitesDomain string

	// Quién opera la instalación (JIGHUB_LEGAL_OWNER, _ADDRESS y _LAW): con los tres se enseñan y se piden las condiciones y la
	// privacidad (LegalConfigured). Ponerlos es aprobar esos textos.
	LegalOwner, LegalAddress, LegalLaw string

	// APIOrgPerMinute (JIGHUB_API_ORG_PER_MINUTE, solo cloud) es el tope por organización de /api/v1; 0, sin tope.
	APIOrgPerMinute int
	// OrgAgentsPerMinute (JIGHUB_ORG_AGENTS_PER_MINUTE) son las peticiones por minuto a la API y /mcp que comparten los agentes
	// de cada organización; uno solo puede llevarse la mitad. Por defecto 6000. 0: sin tope.
	OrgAgentsPerMinute int
}

// OAuthApp son las credenciales de una aplicación OAuth registrada en GitHub o Google. Sin ellas el botón no aparece.
type OAuthApp struct {
	ClientID     string
	ClientSecret string
}

// Enabled dice si hay credenciales.
func (a OAuthApp) Enabled() bool { return a.ClientID != "" && a.ClientSecret != "" }

// ExigeJigd falla si la configuración no dice dónde está jigd.
func (c Config) ExigeJigd() error {
	if c.JigdSocket == "" && c.JigdURL == "" {
		return errors.New("falta la dirección de jigd: pon JIGHUB_JIGD_SOCKET o JIGHUB_JIGD_URL (solo con JIGHUB_DEV=true se usa ~/.jig/jigd.sock)") // idioma: no
	}
	return nil
}

// FromEnv construye la configuración. Cada variable lleva el prefijo JIGHUB_.
func FromEnv() (Config, error) {
	envMu.Lock()
	defer envMu.Unlock()
	envErrs = map[string]error{}
	home, _ := os.UserHomeDir() // si falla, se comprueba abajo, con la carpeta de datos
	mode := Mode(get("JIGHUB_MODE", "single"))
	c := Config{
		Mode:          mode,
		Billing:       get("JIGHUB_BILLING", "sim"),
		Purge:         get("JIGHUB_PURGA", PurgeCount),
		Addr:          get("JIGHUB_ADDR", "127.0.0.1:8080"),
		BaseURL:       get("JIGHUB_BASE_URL", "http://localhost:8080"),
		DatabaseURL:   get("JIGHUB_DATABASE_URL", devDatabaseURL),
		JigdSocket:    get("JIGHUB_JIGD_SOCKET", ""),
		JigdURL:       strings.TrimRight(get("JIGHUB_JIGD_URL", ""), "/"),
		JigdPublicURL: strings.TrimRight(get("JIGHUB_JIGD_PUBLIC_URL", ""), "/"),
		JigdCAFile:    expandHome(get("JIGHUB_JIGD_CA_FILE", ""), home),
		DataDir:       get("JIGHUB_DATA_DIR", "~/.jighub"),
		SpoolDir:      get("JIGHUB_SPOOL_DIR", ""),
		Dev:           getBool("JIGHUB_DEV", false),
		PhotoUpload:   getBool("JIGHUB_FOTO_SUBIDA", false),
		IssueImages:   getBool("JIGHUB_ISSUE_IMAGES", false),
		DiffColor:     getBool("JIGHUB_DIFF_COLOR", false),
		Regex:         getBool("JIGHUB_REGEX", false),
		CodeSearch:    get("JIGHUB_CODE_SEARCH", "postgres"),
		OrgSlug:       get("JIGHUB_ORG_SLUG", "equipo"),
		OrgName:       get("JIGHUB_ORG_NAME", "Equipo"), // idioma: no
		OrgPublic:     get("JIGHUB_ORG_VISIBILITY", "private") == "public",
		SyncAll:       getBool("JIGHUB_SYNC_ALL_PROJECTS", mode != ModeCloud),

		SecretKey:            get("JIGHUB_SECRET_KEY", ""),
		SecretKeyAnterior:    get("JIGHUB_SECRET_KEY_ANTERIOR", ""),
		JigdAudiences:        splitList(get("JIGHUB_JIGD_AUDIENCE", "jigd")),
		RequireDPoP:          getBool("JIGHUB_REQUIRE_DPOP", false),
		LandingJig:           getBool("JIGHUB_LANDING_JIG", false),
		Signup:               get("JIGHUB_SIGNUP", "invite"),
		ProjectCreation:      get("JIGHUB_PROJECT_CREATION", "all"),
		DiskFullFile:         get("JIGHUB_DISK_FULL_FILE", ""),
		SMTP:                 get("JIGHUB_SMTP_ADDR", "") != "" && get("JIGHUB_SMTP_FROM", "") != "",
		SignupBlockedDomains: splitList(get("JIGHUB_SIGNUP_BLOCKED_DOMAINS", "")),
		SignupDomains:        signupDomains(get("JIGHUB_SIGNUP_DOMAINS", "")),
		GitHub:               OAuthApp{ClientID: get("JIGHUB_GITHUB_CLIENT_ID", ""), ClientSecret: get("JIGHUB_GITHUB_CLIENT_SECRET", "")},
		Google:               OAuthApp{ClientID: get("JIGHUB_GOOGLE_CLIENT_ID", ""), ClientSecret: get("JIGHUB_GOOGLE_CLIENT_SECRET", "")},
		OpenOrgs:             getBool("JIGHUB_OPEN_ORG_CREATION", mode == ModeCloud),
		WebhooksAllowPrivate: getBool("JIGHUB_WEBHOOKS_ALLOW_PRIVATE", false),
		SSOAllowPrivate:      getBool("JIGHUB_SSO_ALLOW_PRIVATE", false),
		ImportDir:            get("JIGHUB_IMPORT_DIR", ""),
		ImportMaxMB:          getInt("JIGHUB_IMPORT_MAX_MB", 1024),
		LandMaxMB:            getInt("JIGHUB_LAND_MAX_MB", 0),
		MaxFiles:             getInt("JIGHUB_MAX_FILES", 0),
		ImportAllowHTTP:      getBool("JIGHUB_IMPORT_ALLOW_HTTP", false),
		ImportAllowPrivate:   getBool("JIGHUB_IMPORT_ALLOW_PRIVATE", false),
		GitSocket:            get("JIGHUB_GIT_SOCKET", ""),

		MaxImports:  int(atLeastOne("JIGHUB_MAX_IMPORTS", 3)),
		MaxIndexing: int(atLeastOne("JIGHUB_MAX_INDEXING", 1)),

		OSVURL:     strings.TrimRight(get("JIGHUB_OSV_URL", "https://osv-vulnerabilities.storage.googleapis.com"), "/"),
		OSVMaxMB:   atLeastOne("JIGHUB_OSV_MAX_MB", 1024),
		OSVDBMaxMB: atLeastOne("JIGHUB_OSV_DB_MAX_MB", 2048),

		UpdateCheckURL:  get("JIGHUB_UPDATE_CHECK_URL", ""),
		AlertWebhookURL: get("JIGHUB_ALERT_WEBHOOK_URL", ""),
		HeartbeatURL:    get("JIGHUB_HEARTBEAT_URL", ""),

		SearchIndexMB:      atLeastOne("JIGHUB_SEARCH_INDEX_MB", 256),
		SymbolsMaxMB:       atLeastOne("JIGHUB_SYMBOLS_MAX_MB", 256),
		SearchIndexTotalMB: getInt("JIGHUB_SEARCH_INDEX_TOTAL_MB", searchIndexTotal(mode)),

		SearchVisitorSeconds:     int(min(atLeastOne("JIGHUB_SEARCH_VISITOR_SECONDS", 2), 10)),
		SearchVisitorWaitSeconds: int(min(atLeastOne("JIGHUB_SEARCH_VISITOR_WAIT_SECONDS", 5), 60)),
		SearchVisitorQueue:       int(min(atLeastOne("JIGHUB_SEARCH_VISITOR_QUEUE", 64), 1000)),

		ProposalMaxFiles:  int(min(atLeastOne("JIGHUB_PROPOSAL_MAX_FILES", 0), 1<<20)),
		ProposalMaxFileKB: min(atLeastOne("JIGHUB_PROPOSAL_MAX_FILE_KB", 0), 1<<20),
		ProposalMaxMB:     min(atLeastOne("JIGHUB_PROPOSAL_MAX_MB", 0), 1<<20),

		HeavyMemory:      atLeastOne("JIGHUB_HEAVY_MEMORY_MB", 0) << 20,
		MaxReleaseBuilds: int(atLeastOne("JIGHUB_MAX_RELEASE_BUILDS", 1)),
		MaxDownloads:     int(atLeastOne("JIGHUB_MAX_DOWNLOADS", 4)),
		DownloadMaxMB:    atLeastOne("JIGHUB_DOWNLOAD_MAX_MB", 512),

		CodeJobs:           int(min(atLeastOne("JIGHUB_CODE_JOBS", 0), 1<<10)),
		CodeJobsPerAccount: int(min(atLeastOne("JIGHUB_CODE_JOBS_PER_ACCOUNT", 0), 1<<10)),
		CodeJobSeconds:     int(min(atLeastOne("JIGHUB_CODE_JOB_SECONDS", 0), 3600)),

		MailDailyLimit:   int(getInt("JIGHUB_MAIL_DAILY_LIMIT", dailyMail(mode))),
		MailReserve:      int(getInt("JIGHUB_MAIL_RESERVE", getInt("JIGHUB_MAIL_DAILY_LIMIT", dailyMail(mode))*2/5)),
		MailGroupMinutes: int(getInt("JIGHUB_MAIL_GROUP_MINUTES", 10)),

		SecurityContact:        get("JIGHUB_SECURITY_CONTACT", ""),
		AbuseContact:           get("JIGHUB_ABUSE_CONTACT", get("JIGHUB_SECURITY_CONTACT", "")),
		LegalOwner:             get("JIGHUB_LEGAL_OWNER", ""),
		LegalAddress:           get("JIGHUB_LEGAL_ADDRESS", ""),
		LegalLaw:               get("JIGHUB_LEGAL_LAW", ""),
		ClientIPHeader:         get("JIGHUB_CLIENT_IP_HEADER", ""),
		APIOrgPerMinute:        int(getInt("JIGHUB_API_ORG_PER_MINUTE", defaultAPIOrgPerMinute)),
		AccessCodesPerDay:      int(getInt("JIGHUB_ACCESS_CODES_PER_DAY", defaultAccessCodes(mode))),
		FreeOrgsPerPerson:      int(getInt("JIGHUB_FREE_ORGS_PER_PERSON", 1)),
		OwnerStorageMB:         getInt("JIGHUB_OWNER_STORAGE_MB", ownerStorage(mode)),
		MergedFreeMB:           getInt("JIGHUB_MERGED_FREE_MB", 100),
		StorageTotalMB:         getInt("JIGHUB_STORAGE_TOTAL_MB", cloudOnly(mode, 30*1024)),
		ProjectQuotaMB:         getInt("JIGHUB_PROJECT_QUOTA_MB", 0),
		ProjectsPerDay:         int(getInt("JIGHUB_PROJECTS_PER_DAY", defaultProjectsPerDay(mode))),
		AnonReportsPerHour:     int(getInt("JIGHUB_ANON_REPORTS_PER_HOUR", defaultAnonReportsPerHour(mode))),
		AnalysisUploadsPerHour: int(getInt("JIGHUB_ANALYSIS_UPLOADS_PER_HOUR", cloudOnly(mode, 60))),
		AgentsPerPerson:        int(getInt("JIGHUB_AGENTS_PER_PERSON", defaultAgentsPerPerson(mode))),
		AgentsPerDay:           int(getInt("JIGHUB_AGENTS_PER_DAY", defaultAgentsPerDay(mode))),
		SignupsPerDay:          int(getInt("JIGHUB_SIGNUPS_PER_DAY", defaultSignupsPerDay(mode))),

		ImagesPerHostPerMinute:   int(getInt("JIGHUB_IMG_PER_HOST_PER_MINUTE", cloudOnly(mode, 120))),
		WebhooksPerHostPerMinute: int(getInt("JIGHUB_WEBHOOK_PER_HOST_PER_MINUTE", cloudOnly(mode, 60))),
		WebhooksPerDay:           int(getInt("JIGHUB_WEBHOOK_PER_DAY", cloudOnly(mode, 2000))),
		LabelsPerHour:            int(getInt("JIGHUB_LABELS_PER_HOUR", cloudOnly(mode, 300))),
		LabelsPerDay:             int(getInt("JIGHUB_LABELS_PER_DAY", cloudOnly(mode, 1500))),
		NotesPerHour:             int(getInt("JIGHUB_INCIDENT_NOTES_PER_HOUR", cloudOnly(mode, 60))),
		NotesPerDay:              int(getInt("JIGHUB_INCIDENT_NOTES_PER_DAY", cloudOnly(mode, 300))),

		OrgAgentsPerMinute: int(getInt("JIGHUB_ORG_AGENTS_PER_MINUTE", defaultOrgAgentsPerMinute)),
	}
	for _, sw := range []struct {
		key string
		on  *bool
		def bool
	}{
		{"JIGHUB_GIT_PUSH_MIRROR", &c.GitPushMirror, mode != ModeCloud},
		{"JIGHUB_MIGRATE", &c.Migrate, true},
		{"JIGHUB_OSV", &c.OSV, true},
		{"JIGHUB_PUSH", &c.Push, false},
		{"JIGHUB_TRAFFIC", &c.Traffic, true},
	} {
		on, err := toggle(sw.key, get(sw.key, ""), mode == ModeCloud, sw.def)
		if err != nil {
			return c, err
		}
		*sw.on = on
	}
	perComment, perDay := int64(0), int64(0)
	if mode == ModeCloud {
		perComment, perDay = 10, 30
	}
	c.MentionsPerComment = int(getInt("JIGHUB_MENTIONS_PER_COMMENT", perComment))
	c.NoticesPerDay = int(getInt("JIGHUB_NOTICES_PER_DAY", perDay))
	if v := get("JIGHUB_MAX_ACCOUNTS", ""); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			return c, fmt.Errorf("JIGHUB_MAX_ACCOUNTS: %q no es un número", v) // idioma: no
		}
		c.MaxAccounts = n
	}
	proxies, err := trustedProxies(get("JIGHUB_TRUSTED_PROXIES", ""))
	if err != nil {
		return c, err
	}
	c.TrustedProxies = proxies
	// Fuera del desarrollo no se adivina ~/.jig: puede ser el jigd de otra instalación. serve lo exige (ExigeJigd).
	if c.JigdSocket == "" && c.JigdURL == "" && c.Dev {
		c.JigdSocket = filepath.Join(home, ".jig", "jigd.sock")
	}
	c.JigdSocket = expandHome(c.JigdSocket, home)
	// Sin carpeta personal, "~" quedaría relativo a donde se lance y ahí irían las claves.
	if home == "" && strings.HasPrefix(c.DataDir, "~") {
		return c, errors.New("falta HOME y no se sabe dónde guardar los datos: pon JIGHUB_DATA_DIR con la ruta completa") // idioma: no
	}
	c.DataDir = expandHome(c.DataDir, home)
	if c.SpoolDir == "" { // en el volumen de datos: /tmp puede ser tmpfs, que cuenta como memoria
		c.SpoolDir = filepath.Join(c.DataDir, "recepcion")
	}
	c.SpoolDir = expandHome(c.SpoolDir, home)
	if c.ImportDir == "" {
		c.ImportDir = filepath.Join(c.DataDir, "importaciones")
	}
	c.ImportDir = expandHome(c.ImportDir, home)
	if v := strings.TrimSpace(os.Getenv("JIGHUB_OAUTH_DYNAMIC_REGISTRATION")); v != "" {
		open, err := strconv.ParseBool(v)
		if err != nil {
			return c, fmt.Errorf("JIGHUB_OAUTH_DYNAMIC_REGISTRATION: %q no es true ni false", v) // idioma: no
		}
		c.OAuthDynamic = &open
	}
	poll, err := time.ParseDuration(get("JIGHUB_POLL_EVERY", "3s"))
	if err != nil || poll <= 0 {
		return c, fmt.Errorf("JIGHUB_POLL_EVERY: %q no es una duración mayor que cero, como 3s", get("JIGHUB_POLL_EVERY", "")) // idioma: no
	}
	c.PollEvery = poll
	drain, err := time.ParseDuration(get("JIGHUB_DRAIN_TIMEOUT", "30s"))
	if err != nil || drain <= 0 {
		return c, fmt.Errorf("JIGHUB_DRAIN_TIMEOUT: %q no es una duración como 30s o 2m", get("JIGHUB_DRAIN_TIMEOUT", "")) // idioma: no
	}
	c.DrainTimeout = drain
	if v := get("JIGHUB_ORG_VISIBILITY", "private"); v != "private" && v != "public" {
		return c, fmt.Errorf("JIGHUB_ORG_VISIBILITY: %q no es public ni private", v) // idioma: no
	}
	// Estas dos las leen otros paquetes (internal/db e internal/obs); se comprueban aquí para no arrancar con otro valor.
	if v := get("JIGHUB_DB_MAX_CONNS", ""); v != "" {
		if n, err := strconv.ParseInt(v, 10, 32); err != nil || n < 1 {
			badEnv("JIGHUB_DB_MAX_CONNS", "%q no es un número entero mayor que cero", v) // idioma: no
		}
	}
	if v := get("JIGHUB_LOG_FORMAT", ""); v != "" && !strings.EqualFold(v, "text") && !strings.EqualFold(v, "json") {
		badEnv("JIGHUB_LOG_FORMAT", "%q no existe: usa text o json", v) // idioma: no
	}
	if err := joinEnvErrs(); err != nil {
		return c, err
	}
	if err := c.validate(); err != nil {
		return c, err
	}
	if v := strings.TrimSpace(get("JIGHUB_SITES_DOMAIN", "")); v != "" {
		d, err := sites.ParseDomain(v, c.BaseURL)
		if err != nil {
			return c, fmt.Errorf("JIGHUB_SITES_DOMAIN: %w", err)
		}
		c.SitesDomain = d
	}
	return c, nil
}

// Valores de JIGHUB_PURGA.
const (
	PurgeCount  = "contar"
	PurgeDelete = "borrar"
)

func (c Config) validate() error {
	switch c.Mode {
	case ModeSingle, ModeCloud:
	default:
		return fmt.Errorf("JIGHUB_MODE=%q no existe: usa single o cloud", c.Mode) // idioma: no
	}
	switch c.CodeSearch {
	case "", "postgres", "compare", "engine":
	default:
		return fmt.Errorf("JIGHUB_CODE_SEARCH=%q no existe: usa postgres, compare o engine", c.CodeSearch) // idioma: no
	}
	switch c.Purge {
	case "", PurgeCount, PurgeDelete:
	default:
		return fmt.Errorf("JIGHUB_PURGA=%q no existe: usa contar o borrar", c.Purge) // idioma: no
	}
	if c.OSV && !strings.HasPrefix(c.OSVURL, "http://") && !strings.HasPrefix(c.OSVURL, "https://") {
		return fmt.Errorf("JIGHUB_OSV_URL debe empezar por http:// o https://: %q", SinClave(c.OSVURL)) // idioma: no
	}
	if c.UpdateCheckURL != "" {
		u, err := url.Parse(c.UpdateCheckURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
			return fmt.Errorf("JIGHUB_UPDATE_CHECK_URL debe ser una dirección http:// o https:// sin usuario, parámetros ni fragmento") // idioma: no
		}
	}
	for _, secret := range [][2]string{{"JIGHUB_ALERT_WEBHOOK_URL", c.AlertWebhookURL}, {"JIGHUB_HEARTBEAT_URL", c.HeartbeatURL}} {
		if secret[1] == "" {
			continue
		}
		if u, err := url.Parse(secret[1]); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return fmt.Errorf("%s debe ser una dirección http:// o https://", secret[0]) // idioma: no
		}
	}
	if c.Billing != "sim" {
		return fmt.Errorf("JIGHUB_BILLING=%q no existe: solo se admite sim (modo de prueba, no cobra nada)", c.Billing) // idioma: no
	}
	switch c.ProjectCreation {
	case "all", "admin":
	default:
		return fmt.Errorf("JIGHUB_PROJECT_CREATION=%q no existe: usa all o admin", c.ProjectCreation) // idioma: no
	}
	if c.MaxAccounts < 0 {
		return fmt.Errorf("JIGHUB_MAX_ACCOUNTS no puede ser negativo (0, sin tope)") // idioma: no
	}
	if c.SignupsPerDay < 0 {
		return fmt.Errorf("JIGHUB_SIGNUPS_PER_DAY no puede ser negativo (0, sin tope)") // idioma: no
	}
	switch c.Signup {
	case "invite", "open", "closed":
	default:
		return fmt.Errorf("JIGHUB_SIGNUP=%q no existe: usa invite, open o closed", c.Signup) // idioma: no
	}
	if len(c.JigdAudiences) == 0 {
		return fmt.Errorf("JIGHUB_JIGD_AUDIENCE no puede quedar vacía") // idioma: no
	}
	if !strings.HasPrefix(c.BaseURL, "http://") && !strings.HasPrefix(c.BaseURL, "https://") {
		return fmt.Errorf("JIGHUB_BASE_URL debe empezar por http:// o https://: %q", SinClave(c.BaseURL)) // idioma: no
	}
	if c.Mode == ModeCloud {
		return c.validateCloud()
	}
	return nil
}

// SinClave quita el usuario y la contraseña de una dirección antes de escribirla en un mensaje.
func SinClave(v string) string {
	arroba := strings.LastIndex(v, "@")
	if arroba < 0 {
		return v
	}
	esquema, _, hay := strings.Cut(v, "://")
	if !hay {
		return "***" + v[arroba:]
	}
	return esquema + "://***" + v[arroba:]
}

// Secure dice si las cookies deben llevar Secure (todo salvo desarrollo en http).
func (c Config) Secure() bool { return strings.HasPrefix(c.BaseURL, "https://") && !c.Dev }

// signupDomains lee los dominios admitidos: en minúsculas y sin la arroba que a veces se escribe delante.
func signupDomains(s string) []string {
	var out []string
	for _, d := range splitList(s) {
		if d = strings.ToLower(strings.TrimPrefix(d, "@")); d != "" {
			out = append(out, d)
		}
	}
	return out
}

func splitList(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// Lo más ancho que se admite declarar como proxy. Las redes privadas entran (10.0.0.0/8, y fc00::/7 aparte); las de los
// proxies públicos conocidos son bastante más estrechas.
const (
	minProxyBits4 = 8
	minProxyBits6 = 16
)

var uniqueLocal = netip.MustParsePrefix("fc00::/7")

// trustedProxies lee JIGHUB_TRUSTED_PROXIES. Una red demasiado ancha se rechaza: quien esté dentro puede decir que es otro.
// Una IPv4 escrita como IPv6 (::ffff:a.b.c.d/104) queda como IPv4, que es como se compara al llegar la conexión.
func trustedProxies(v string) ([]netip.Prefix, error) {
	var out []netip.Prefix
	for _, s := range splitList(v) {
		p, err := netip.ParsePrefix(s)
		if err != nil {
			a, aerr := netip.ParseAddr(s)
			if aerr != nil || a.Zone() != "" {
				return nil, fmt.Errorf("JIGHUB_TRUSTED_PROXIES: %q no es una dirección IP ni una red como 10.0.0.0/8", s) // idioma: no
			}
			a = a.Unmap()
			p = netip.PrefixFrom(a, a.BitLen())
		}
		if p.Addr().Is4In6() {
			if p.Bits() < 96 {
				return nil, fmt.Errorf("JIGHUB_TRUSTED_PROXIES: %q no coincidiría con ninguna conexión: escribe la red en IPv4", s) // idioma: no
			}
			p = netip.PrefixFrom(p.Addr().Unmap(), p.Bits()-96)
		}
		private := p.Bits() >= uniqueLocal.Bits() && uniqueLocal.Contains(p.Addr())
		if p.Addr().Is4() && p.Bits() < minProxyBits4 || p.Addr().Is6() && p.Bits() < minProxyBits6 && !private {
			return nil, fmt.Errorf("JIGHUB_TRUSTED_PROXIES: %q es demasiado ancha (mínimo /%d en IPv4 y /%d en IPv6, o dentro de fc00::/7): declara solo tu proxy", // idioma: no
				s, minProxyBits4, minProxyBits6)
		}
		out = append(out, p.Masked())
	}
	return out, nil
}

func expandHome(p, home string) string {
	if p == "~" {
		return home
	}
	if strings.HasPrefix(p, "~/") {
		return filepath.Join(home, p[2:])
	}
	return p
}

// LegalConfigured dice si constan el responsable, su dirección y la ley aplicable. Sin los tres no hay condiciones que aceptar.
func (c Config) LegalConfigured() bool {
	return c.LegalOwner != "" && c.LegalAddress != "" && c.LegalLaw != ""
}

// toggle interpreta un interruptor de función (on | off) sin lo que sobre (espacios, comillas, un comentario detrás:
// EnvironmentFile de systemd no lo quita). Sin valor es `def`. Un valor que no se entiende: en la nube, con el registro abierto a
// cualquiera, cuenta como apagado y no impide arrancar; en una empresa se dice al arrancar.
func toggle(key, v string, cloud, def bool) (bool, error) {
	clean, _, _ := strings.Cut(v, "#")
	switch strings.ToLower(strings.Trim(strings.TrimSpace(clean), `"'`)) {
	case "on":
		return true, nil
	case "off":
		return false, nil
	case "":
		return def, nil
	}
	if cloud {
		return false, nil
	}
	return false, fmt.Errorf("%s: %q no es on ni off", key, v) // idioma: no
}

func get(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}

func getInt(key string, def int64) int64 {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return def
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n < 0 {
		badEnv(key, "%q no es un número entero de 0 o más (sin comillas, unidades ni comentario detrás)", v) // idioma: no
		return def
	}
	return n
}

// Lo mal escrito impide arrancar: cambiarlo en silencio por el valor por omisión dejaría, por ejemplo, sin tope lo que en
// `single` no lo tiene. getInt y getBool anotan aquí y FromEnv lo devuelve todo junto.
var (
	envMu   sync.Mutex
	envErrs map[string]error
)

func badEnv(key, format string, a ...any) {
	envErrs[key] = fmt.Errorf("%s: "+format, append([]any{key}, a...)...)
}

func joinEnvErrs() error {
	if len(envErrs) == 0 {
		return nil
	}
	errs := make([]error, 0, len(envErrs))
	for _, k := range slices.Sorted(maps.Keys(envErrs)) {
		errs = append(errs, envErrs[k])
	}
	return fmt.Errorf("hay variables mal escritas; corrígelas, o quítalas para usar el valor por omisión:\n%w", errors.Join(errs...)) // idioma: no
}

// defaultOrgAgentsPerMinute es el cupo común de los agentes de una organización: el mismo techo que el de una cuenta, para
// que un enjambre de 50 (unas 900 por minuto) quepa de sobra.
const defaultOrgAgentsPerMinute = 6000

func defaultAgentsPerPerson(mode Mode) int64 {
	if mode == ModeCloud {
		return 50
	}
	return 0
}

// defaultAgentsPerDay es el tope de altas si no se fija JIGHUB_AGENTS_PER_DAY: en la nube, lo justo para llenar en un día el
// tope de agentes activos.
func defaultAgentsPerDay(mode Mode) int64 {
	if mode == ModeCloud {
		return 50
	}
	return 0
}

// dailyMail es el cupo de correo por omisión: en la nube, lo que deja un plan gratuito de 100 al día compartido.
func dailyMail(mode Mode) int64 {
	if mode == ModeCloud {
		return 60
	}
	return 0
}

// atLeastOne es getInt para topes: 0 no significa «ninguno» ni «sin tope».
func atLeastOne(key string, def int64) int64 {
	if n := getInt(key, def); n > 0 {
		return n
	}
	return def
}

func getBool(key string, def bool) bool {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return def
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		badEnv(key, "%q no es true ni false (o 1 y 0)", v) // idioma: no
		return def
	}
	return b
}

// defaultAnonReportsPerHour es el tope de reportes sin cuenta por dirección si no se fija JIGHUB_ANON_REPORTS_PER_HOUR.
func defaultAnonReportsPerHour(mode Mode) int64 {
	if mode == ModeCloud {
		return 5
	}
	return 0
}

// defaultProjectsPerDay es el cupo diario si no se fija JIGHUB_PROJECTS_PER_DAY.
func defaultProjectsPerDay(mode Mode) int64 {
	if mode == ModeCloud {
		return 10
	}
	return 0
}

// cloudOnly es el valor por omisión de un tope que en single no se pone.
func cloudOnly(mode Mode, n int64) int64 {
	if mode == ModeCloud {
		return n
	}
	return 0
}

// defaultSignupsPerDay es el tope de altas por día si no se fija JIGHUB_SIGNUPS_PER_DAY.
func defaultSignupsPerDay(mode Mode) int64 {
	if mode == ModeCloud {
		return 50
	}
	return 0
}

// searchIndexTotal es el tope del índice de búsqueda entre todos los proyectos si no se fija JIGHUB_SEARCH_INDEX_TOTAL_MB.
func searchIndexTotal(mode Mode) int64 {
	if mode == ModeCloud {
		return 10 * 1024
	}
	return 0
}

// ownerStorage es el tope de espacio por dueño si no se fija JIGHUB_OWNER_STORAGE_MB.
func ownerStorage(mode Mode) int64 {
	if mode == ModeCloud {
		return 5 * 1024
	}
	return 0
}
