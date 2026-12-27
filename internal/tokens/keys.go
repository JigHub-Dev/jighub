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

// KeyActivateAfter es cuánto lleva publicada una clave nueva antes de que se firme con ella. El JWKS se sirve con 5 minutos de
// caché y jigd suele leer una copia que se baja cada minuto: firmar antes haría que rechazase tokens recién emitidos.
const KeyActivateAfter = 10 * time.Minute

type loadedKey struct {
	kid     string
	pub     ed25519.PublicKey
	priv    ed25519.PrivateKey // nil si no se pudo abrir (clave maestra distinta): solo sirve para verificar
	created time.Time
	retired bool
}

// Keyring guarda las claves de firma Ed25519: la actual, que pasa a firmar cuando lleva un rato publicada, y las retiradas,
// que siguen en el JWKS un día.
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
	if _, ok := k.current(); !ok {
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

// current es la clave más nueva sin retirar que se puede abrir.
func (k *Keyring) current() (loadedKey, bool) {
	k.mu.RLock()
	defer k.mu.RUnlock()
	for _, lk := range k.keys {
		if !lk.retired && lk.priv != nil {
			return lk, true
		}
	}
	return loadedKey{}, false
}

// signer es la clave con la que se firma: la actual, salvo que lleve publicada menos de KeyActivateAfter; entonces sigue la
// anterior. Si ninguna lleva tanto (instalación nueva), la publicada hace más. Sale de lo guardado y de la hora, así que dos
// procesos eligen la misma.
func (k *Keyring) signer() (loadedKey, bool) {
	cur, ok := k.current()
	if !ok {
		return loadedKey{}, false
	}
	k.mu.RLock()
	defer k.mu.RUnlock()
	out, seen := cur, false
	for _, lk := range k.keys { // la más nueva primero: desde la actual hacia atrás
		seen = seen || lk.kid == cur.kid
		if !seen || lk.priv == nil {
			continue
		}
		out = lk
		if k.now().Sub(lk.created) >= KeyActivateAfter {
			break
		}
	}
	return out, true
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
	lk, ok := k.signer()
	if !ok {
		return "", nil, errors.New("no hay clave de firma activa") // idioma: no: lo leen la API o los registros
	}
	return lk.kid, lk.priv, nil
}

// Rotate crea una clave nueva, la publica y retira las anteriores (siguen en el JWKS KeyDropAfter más). Se firma con ella
// pasado KeyActivateAfter: hasta entonces jigd la aprende y nada de lo emitido se rechaza.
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

// RotateNow es la rotación de una clave comprometida: la nueva firma ya y todas las demás dejan de publicarse. Lo que jigd
// reciba firmado con la nueva antes de releer el JWKS (hasta un minuto) se rechaza, y a cambio lo robado deja de valer.
func (k *Keyring) RotateNow(ctx context.Context) (string, error) {
	kid, err := k.Rotate(ctx)
	if err != nil {
		return "", err
	}
	if err := k.q.DropOtherSigningKeys(ctx, kid); err != nil {
		return "", err
	}
	return kid, k.reload(ctx)
}

// RotateIfOld rota la clave activa si pasó KeyMaxAge. Devuelve si rotó.
func (k *Keyring) RotateIfOld(ctx context.Context) (bool, error) {
	lk, ok := k.current()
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
