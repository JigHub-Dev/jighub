package tokens

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/secretbox"
	"jighub/internal/store"
)

// KeyDropAfter es cuánto sigue publicada una clave retirada: más que la vida de un token (5 min) y que cualquier caché
// razonable del JWKS.
const KeyDropAfter = 24 * time.Hour

// KeyMaxAge es la edad tras la cual la clave activa se rota sola.
const KeyMaxAge = 30 * 24 * time.Hour

type loadedKey struct {
	kid     string
	pub     ed25519.PublicKey
	priv    ed25519.PrivateKey // nil si no se pudo abrir (clave maestra distinta): solo sirve para verificar
	created time.Time
	retired bool
}

// Keyring guarda las claves de firma Ed25519: una activa que firma y las retiradas que siguen en el JWKS un día.
type Keyring struct {
	q      store.Querier
	master []byte
	now    func() time.Time

	mu       sync.RWMutex
	keys     []loadedKey // la más nueva primero
	loadedAt time.Time
}

// NewKeyring carga las claves y crea la primera si no hay ninguna.
func NewKeyring(ctx context.Context, q store.Querier, master []byte) (*Keyring, error) {
	k := &Keyring{q: q, master: master, now: time.Now}
	if err := k.reload(ctx); err != nil {
		return nil, err
	}
	if _, ok := k.active(); !ok {
		if _, err := k.Rotate(ctx); err != nil {
			return nil, err
		}
	}
	return k, nil
}

func (k *Keyring) reload(ctx context.Context) error {
	rows, err := k.q.ListSigningKeys(ctx)
	if err != nil {
		return err
	}
	var keys []loadedKey
	for _, r := range rows {
		lk := loadedKey{kid: r.Kid, pub: ed25519.PublicKey(r.PublicKey), created: r.CreatedAt.Time, retired: r.RetireAt.Valid}
		if r.Alg != AlgEd25519 || len(lk.pub) != ed25519.PublicKeySize {
			continue
		}
		if seed, err := secretbox.Open(k.master, r.Kid, r.PrivateWrapped); err == nil && len(seed) == ed25519.SeedSize {
			lk.priv = ed25519.NewKeyFromSeed(seed)
		}
		keys = append(keys, lk)
	}
	k.mu.Lock()
	k.keys, k.loadedAt = keys, k.now()
	k.mu.Unlock()
	return nil
}

func (k *Keyring) active() (loadedKey, bool) {
	k.mu.RLock()
	defer k.mu.RUnlock()
	for _, lk := range k.keys {
		if !lk.retired && lk.priv != nil {
			return lk, true
		}
	}
	return loadedKey{}, false
}

// refreshIfStale vuelve a leer la base si hace más de 30 s (otro proceso pudo rotar las claves).
func (k *Keyring) refreshIfStale(ctx context.Context) {
	k.mu.RLock()
	stale := k.now().Sub(k.loadedAt) > 30*time.Second
	k.mu.RUnlock()
	if stale {
		_ = k.reload(ctx)
	}
}

// Active devuelve el identificador y la clave privada con la que se firma ahora.
func (k *Keyring) Active(ctx context.Context) (string, ed25519.PrivateKey, error) {
	k.refreshIfStale(ctx)
	lk, ok := k.active()
	if !ok {
		return "", nil, errors.New("no hay clave de firma activa")
	}
	return lk.kid, lk.priv, nil
}

// Rotate crea una clave nueva, la deja activa y retira las anteriores (siguen en el JWKS KeyDropAfter más).
func (k *Keyring) Rotate(ctx context.Context) (string, error) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return "", err
	}
	kid, err := jwkOfEd25519(pub).Thumbprint()
	if err != nil {
		return "", err
	}
	wrapped, err := secretbox.Seal(k.master, kid, priv.Seed())
	if err != nil {
		return "", err
	}
	if err := k.q.InsertSigningKey(ctx, store.InsertSigningKeyParams{Kid: kid, Alg: AlgEd25519, PublicKey: pub, PrivateWrapped: wrapped}); err != nil {
		return "", err
	}
	if err := k.q.RetireSigningKeys(ctx, store.RetireSigningKeysParams{Kid: kid, DropAt: pgtype.Timestamptz{Time: k.now().Add(KeyDropAfter), Valid: true}}); err != nil {
		return "", err
	}
	return kid, k.reload(ctx)
}

// RotateIfOld rota la clave activa si pasó KeyMaxAge. Devuelve si rotó.
func (k *Keyring) RotateIfOld(ctx context.Context) (bool, error) {
	lk, ok := k.active()
	if ok && k.now().Sub(lk.created) < KeyMaxAge {
		return false, nil
	}
	_, err := k.Rotate(ctx)
	return err == nil, err
}

// JWKS devuelve las claves públicas publicables: la activa y las retiradas que aún no se descartan. Lee siempre la base: durante
// una actualización hay dos procesos y el que responde a jigd debe publicar la clave con la que acaba de firmar el otro.
func (k *Keyring) JWKS(ctx context.Context) JWKS {
	_ = k.reload(ctx)
	k.mu.RLock()
	defer k.mu.RUnlock()
	out := JWKS{Keys: []JWK{}}
	for _, lk := range k.keys {
		j := jwkOfEd25519(lk.pub)
		j.Kid, j.Use, j.Alg = lk.kid, "sig", AlgEd25519
		out.Keys = append(out.Keys, j)
	}
	return out
}
