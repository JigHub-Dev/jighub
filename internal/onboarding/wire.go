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
	MaxMB        int64  // JIGHUB_IMPORT_MAX_MB: tope de la historia que se envía a un repositorio externo (0, el del envío)
	AllowHTTP    bool   // JIGHUB_IMPORT_ALLOW_HTTP
	AllowPrivate bool   // JIGHUB_IMPORT_ALLOW_PRIVATE
	Cloud        bool   // modo cloud: el nombre en jigd lleva la organización
	SSHDir       string // known_hosts de ssh; vacío: WorkDir/ssh
	GitSocket    string // JIGHUB_GIT_SOCKET: servicio que corre git como otro usuario; en cloud, sin él no corre git
	// PushMirrorOff es JIGHUB_GIT_PUSH_MIRROR=off: sin envíos a repositorios externos.
	PushMirrorOff bool
	// PushAllowPrivate: los envíos pueden ir a la red interna, como los webhooks.
	PushAllowPrivate bool
}

// New arma el servicio.
func New(pool *pgxpool.Pool, jd Jigd, az *authz.Authorizer, masterKey []byte, st Settings) (*Service, error) {
	if err := os.MkdirAll(st.WorkDir, 0o755); err != nil {
		return nil, err
	}
	abs, err := filepath.Abs(st.WorkDir) // jigd recibe rutas absolutas
	if err != nil {
		return nil, err
	}
	gitsandbox.Configure(st.GitSocket, st.Cloud)
	return &Service{Pool: pool, Q: store.New(db.Joined{Pool: pool}), Authz: az, JD: jd, Policy: Policy{AllowHTTP: st.AllowHTTP, AllowPrivate: st.AllowPrivate},
		WorkDir: abs, MasterKey: masterKey, PushMirrorOff: st.PushMirrorOff, PushAllowPrivate: st.PushAllowPrivate, Cloud: st.Cloud, MaxRepoBytes: st.MaxMB << 20, SSHDir: st.SSHDir}, nil
}

// GitAvailable dice si se puede lanzar git: el binario está en el PATH y, en cloud, hay usuario aislado. Sin eso no salen los envíos.
func GitAvailable() bool {
	_, err := exec.LookPath("git")
	return err == nil && gitsandbox.Ready()
}
