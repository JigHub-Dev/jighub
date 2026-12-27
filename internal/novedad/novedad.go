// Package novedad avisa a quien administra de que hay una versión nueva de jighub (JIGHUB_UPDATE_CHECK_URL; vacía, apagado).
// Pide como mucho una vez al día un documento pequeño, {"version": "…", "notas": "https://…"}, sin mandar nada de la
// instalación: sin parámetros, sin User-Agent, sin cookies y sin decir qué versión corre. La comparación se hace aquí.
package novedad

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/netguard"
)

// Claves de instance_settings: cuándo se pidió por última vez y lo último que se entendió.
const (
	attemptKey = "version_publicada_intento"
	resultKey  = "version_publicada"
)

const (
	// Every es lo mínimo entre dos peticiones, hayan ido bien o no.
	Every    = 24 * time.Hour
	timeout  = 10 * time.Second
	maxBytes = 16 << 10
	maxNotes = 500
)

// Published es lo que dice el documento.
type Published struct {
	Version string `json:"version"`
	Notes   string `json:"notas"`
}

// State es lo último que se entendió y cuándo; en cero si nunca se consiguió.
type State struct {
	Published
	Checked time.Time
}

// NewClient es el cliente de la consulta. La dirección la pone quien instala, así que puede ser un espejo de su red interna.
// No sigue ninguna redirección: no se acaba en otra máquina ni en otro esquema.
func NewClient() *http.Client {
	return netguard.NewClient(netguard.Options{AllowPrivate: true, Timeout: timeout})
}

// Check pide el documento si hace al menos Every de la última petición y guarda lo que diga. Si falla, queda lo anterior y no
// se repite hasta que pase el plazo.
func Check(ctx context.Context, pool *pgxpool.Pool, client *http.Client, address string) error {
	// El turno se toma antes de pedir y en una sola sentencia: ni un reintento ni otro proceso repiten la petición.
	tag, err := pool.Exec(ctx, `INSERT INTO instance_settings (key, value) VALUES ($1, '')
		ON CONFLICT (key) DO UPDATE SET updated_at = now() WHERE instance_settings.updated_at <= now() - make_interval(secs => $2)`,
		attemptKey, Every.Seconds())
	if err != nil || tag.RowsAffected() == 0 {
		return err
	}
	p, err := fetch(ctx, client, address)
	if err != nil {
		return err
	}
	data, err := json.Marshal(p)
	if err != nil {
		return err
	}
	_, err = pool.Exec(ctx, `INSERT INTO instance_settings (key, value) VALUES ($1, $2)
		ON CONFLICT (key) DO UPDATE SET value = excluded.value, updated_at = now()`, resultKey, string(data))
	return err
}

// Read devuelve lo último guardado.
func Read(ctx context.Context, pool *pgxpool.Pool) (State, error) {
	var value string
	var s State
	err := pool.QueryRow(ctx, `SELECT value, updated_at FROM instance_settings WHERE key = $1`, resultKey).Scan(&value, &s.Checked)
	if errors.Is(err, pgx.ErrNoRows) {
		return State{}, nil
	}
	if err != nil {
		return State{}, err
	}
	if err := json.Unmarshal([]byte(value), &s.Published); err != nil {
		return State{}, err
	}
	return s, nil
}

func fetch(ctx context.Context, client *http.Client, address string) (Published, error) {
	var p Published
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return p, err
	}
	req.Header.Set("User-Agent", "") // vacío: Go no manda la cabecera
	resp, err := client.Do(req)
	if err != nil {
		return p, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return p, fmt.Errorf("respondió %d", resp.StatusCode) // idioma: no: registro o mensaje para quien opera
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return p, err
	}
	if len(body) > maxBytes {
		return p, fmt.Errorf("el documento pasa de %d KB", maxBytes>>10) // idioma: no: registro o mensaje para quien opera
	}
	if err := json.Unmarshal(body, &p); err != nil {
		return p, fmt.Errorf("el documento no es el JSON esperado: %w", err) // idioma: no: registro o mensaje para quien opera
	}
	if _, ok := parts(p.Version); !ok {
		return Published{}, errors.New("el documento no trae una versión que se entienda") // idioma: no: registro o mensaje para quien opera
	}
	if u, err := url.Parse(p.Notes); err != nil || u.Scheme != "https" || u.Host == "" || len(p.Notes) > maxNotes {
		return Published{}, errors.New("el documento no trae un enlace https a las notas") // idioma: no: registro o mensaje para quien opera
	}
	return p, nil
}

var (
	versionShape = regexp.MustCompile(`^[v@]?\d{1,9}((\.|-r|@)\d{1,9}){0,3}$`)
	digits       = regexp.MustCompile(`\d+`)
)

// parts lee «1396-r26», «v1396@26», «@1799» o «1.2.3» como números.
func parts(version string) ([4]int, bool) {
	var n [4]int
	if !versionShape.MatchString(version) {
		return n, false
	}
	for i, d := range digits.FindAllString(version, len(n)) {
		n[i], _ = strconv.Atoi(d) // como mucho 9 cifras: cabe
	}
	return n, true
}

// Newer dice si publicada es posterior a propia. Lo que no son números (una compilación «dev») no se compara.
func Newer(own, published string) bool {
	a, ok1 := parts(own)
	b, ok2 := parts(published)
	if !ok1 || !ok2 {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return b[i] > a[i]
		}
	}
	return false
}
