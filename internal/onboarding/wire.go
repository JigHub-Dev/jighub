package onboarding

import (
	"os"
	"os/exec"
	"path/filepath"

	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/authz"
	"jighub/internal/db"
	"jighub/internal/gitsandbox"
	"jighub/internal/store"
)

// Settings es la configuración de la instalación que importa a este paquete (JIGHUB_IMPORT_*).
type Settings struct {
	WorkDir      string // JIGHUB_IMPORT_DIR; jigd tiene que poder leerlo con la misma ruta
	MaxMB        int64  // JIGHUB_IMPORT_MAX_MB: tope de un repositorio clonado (0, sin tope)
	AllowHTTP    bool   // JIGHUB_IMPORT_ALLOW_HTTP
	AllowPrivate bool   // JIGHUB_IMPORT_ALLOW_PRIVATE
	Cloud        bool   // modo cloud: el nombre en jigd lleva la organización
	SSHDir       string // known_hosts de ssh; vacío: WorkDir/ssh
	GitSocket    string // JIGHUB_GIT_SOCKET: servicio que corre git como otro usuario; en cloud, sin él no corre git
	GitImportOff bool   // JIGHUB_GIT_IMPORT=off: sin importar desde una dirección
	GitMirrorOff bool   // JIGHUB_GIT_MIRROR=off: sin espejos entrantes
	// PushMirrorOff es JIGHUB_GIT_PUSH_MIRROR=off: sin envíos a repositorios externos.
	PushMirrorOff bool
	// PushAllowPrivate: los envíos pueden ir a la red interna, como los webhooks.
	PushAllowPrivate bool
}

// New arma el servicio. Enqueue y AfterRegister los conecta quien crea la cola (cmd/jighub).
func New(pool *pgxpool.Pool, jd Jigd, az *authz.Authorizer, masterKey []byte, st Settings) (*Service, error) {
	if err := os.MkdirAll(st.WorkDir, 0o755); err != nil {
		return nil, err
	}
	abs, err := filepath.Abs(st.WorkDir) // jigd recibe rutas absolutas
	if err != nil {
		return nil, err
	}
	gitsandbox.Configure(st.GitSocket, st.Cloud)
	gitImportClosed.Store(st.GitImportOff)
	return &Service{Pool: pool, Q: store.New(db.Joined{Pool: pool}), Authz: az, JD: jd, Policy: Policy{AllowHTTP: st.AllowHTTP, AllowPrivate: st.AllowPrivate},
		WorkDir: abs, MasterKey: masterKey, GitImportOff: st.GitImportOff, GitMirrorOff: st.GitMirrorOff, PushMirrorOff: st.PushMirrorOff, PushAllowPrivate: st.PushAllowPrivate, Cloud: st.Cloud, MaxRepoBytes: st.MaxMB << 20, SSHDir: st.SSHDir}, nil
}

// GitAvailable dice si se puede lanzar git: el binario está en el PATH y, en cloud, hay usuario aislado. Sin eso no se importa.
func GitAvailable() bool {
	_, err := exec.LookPath("git")
	return err == nil && gitsandbox.Ready()
}
