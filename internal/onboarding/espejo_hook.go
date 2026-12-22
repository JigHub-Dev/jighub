package onboarding

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/store"
)

// Webhook entrante del espejo (docs/ESPEJO-ENTRANTE.md): GitHub o GitLab avisan de que hubo cambios y jighub encola una sincronización.
// El aviso no trae nada que se use: lo que entra sale siempre del fetch.

// HookDelivery es lo que llegó al webhook: las cabeceras que autentican y el cuerpo que firma GitHub.
type HookDelivery struct {
	Signature   string // X-Hub-Signature-256 (GitHub, Gitea, Forgejo)
	GitLabToken string // X-Gitlab-Token
	Body        []byte
}

// ErrHookRejected es la única respuesta a un aviso que no se acepta: no dice si el espejo existe.
var ErrHookRejected = errors.New("aviso no autorizado")

// hookEvery es lo mínimo entre dos sincronizaciones que arrancan por el aviso entrante de un mismo espejo.
const hookEvery = time.Minute

// hookAAD separa el secreto del webhook del token de la misma fila: intercambiar las columnas en la base no abre ninguno.
func hookAAD(id uuid.UUID) uuid.UUID { return uuid.NewSHA1(id, []byte("webhook")) }

func (s *Service) newHookSecret(mirrorID uuid.UUID) ([]byte, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return nil, err
	}
	return s.seal(hookAAD(mirrorID), base64.RawURLEncoding.EncodeToString(b))
}

func (d HookDelivery) signedWith(secret string) bool {
	if d.Signature != "" {
		mac := hmac.New(sha256.New, []byte(secret))
		mac.Write(d.Body)
		got, err := hex.DecodeString(strings.TrimPrefix(d.Signature, "sha256="))
		return err == nil && strings.HasPrefix(d.Signature, "sha256=") && hmac.Equal(got, mac.Sum(nil))
	}
	// Se comparan resúmenes para que tampoco el largo del secreto se note en el tiempo.
	a, b := sha256.Sum256([]byte(d.GitLabToken)), sha256.Sum256([]byte(secret))
	return d.GitLabToken != "" && subtle.ConstantTimeCompare(a[:], b[:]) == 1
}

// MirrorHookExpected dice, antes de leer el cuerpo, si el aviso puede aceptarse: el espejo existe y tiene secreto y, en GitLab
// (que manda el secreto en la cabecera), el secreto es ese. La firma de GitHub se comprueba después sobre el cuerpo. org es de
// quién es el espejo, para repartir las lecturas.
func (s *Service) MirrorHookExpected(ctx context.Context, id uuid.UUID, d HookDelivery) (org uuid.UUID, ok bool, err error) {
	m, err := s.Q.GetMirror(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, false, nil
	}
	if err != nil || len(m.HookSealed) == 0 {
		return uuid.Nil, false, err
	}
	if d.Signature != "" {
		return m.OrgID, true, nil
	}
	secret, err := s.open(hookAAD(m.ID), m.HookSealed)
	if err != nil {
		return uuid.Nil, false, err
	}
	return m.OrgID, d.signedWith(secret), nil
}

// ReceiveMirrorHook comprueba el aviso y, si el espejo está activo, encola una sincronización. Devuelve ErrHookRejected igual para un
// espejo que no existe y para una firma mala.
func (s *Service) ReceiveMirrorHook(ctx context.Context, id uuid.UUID, d HookDelivery) error {
	m, err := s.Q.GetMirror(ctx, id)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	secret := ""
	if err == nil && len(m.HookSealed) > 0 {
		if secret, err = s.open(hookAAD(m.ID), m.HookSealed); err != nil {
			return err
		}
	}
	// Sin secreto se comprueba igual, contra uno que nadie conoce, para tardar lo mismo.
	known := secret != ""
	if !known {
		secret = uuid.NewString()
	}
	if !d.signedWith(secret) || !known {
		return ErrHookRejected
	}
	if s.GitMirrorOff { // el aviso se da por recibido y no trae nada
		return nil
	}
	if s.EnqueueMirror == nil {
		return errors.New("la cola de trabajos no está conectada")
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, "SELECT set_config('jighub.org_id', $1, true)", m.OrgID.String()); err != nil {
		return err
	}
	if _, err := store.New(tx).MirrorHooked(ctx, id); errors.Is(err, pgx.ErrNoRows) {
		return nil // pausado
	} else if err != nil {
		return err
	}
	// Un aviso por espejo y minuto encola enseguida; los demás quedan anotados y los recoge el reloj.
	hit, err := store.New(tx).HitThrottle(ctx, store.HitThrottleParams{Key: "espejo-aviso:" + id.String(), WindowSeconds: hookEvery.Seconds()})
	if err != nil {
		return err
	}
	if hit.Hits == 1 {
		if err := s.EnqueueMirror(ctx, tx, id, false); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// MirrorHookSecret devuelve el secreto del webhook para mostrarlo. Solo a quien tiene `project.visibility`; "" si no hay.
func (s *Service) MirrorHookSecret(ctx context.Context, c accounts.Caller, p store.Project) (string, error) {
	if !s.Authz.Can(ctx, c.Actor, authz.ProjectVisibility, authz.ProjectRes(p)) {
		return "", forbidden("El secreto del webhook lo ve el dueño del proyecto.")
	}
	m, err := s.loadMirror(ctx, c, p, false)
	if err != nil || len(m.HookSealed) == 0 {
		return "", err
	}
	return s.open(hookAAD(m.ID), m.HookSealed)
}

// RotateMirrorHook cambia el secreto del webhook: el anterior deja de valer en el acto.
func (s *Service) RotateMirrorHook(ctx context.Context, c accounts.Caller, p store.Project) error {
	if !s.Authz.Can(ctx, c.Actor, authz.ProjectVisibility, authz.ProjectRes(p)) {
		return forbidden("El secreto del webhook lo cambia el dueño del proyecto.")
	}
	m, err := s.loadMirror(ctx, c, p, false)
	if err != nil {
		return err
	}
	sealed, err := s.newHookSecret(m.ID)
	if err != nil {
		return err
	}
	return s.tx(ctx, &p.OrgID, func(q *store.Queries) error {
		if err := q.SetMirrorHook(ctx, store.SetMirrorHookParams{ID: m.ID, HookSealed: sealed}); err != nil {
			return err
		}
		return s.mirrorAudit(ctx, q, &c, p, ActMirrorHook, nil)
	})
}
