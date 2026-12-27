package tokens

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/rls"
	"jighub/internal/store"
)

// AccessTTL es la vida de un token hacia jigd: 5 minutos, como se decidió (docs/DECISIONES.md). Un token robado
// caduca solo y, con DPoP, no sirve sin la clave de quien lo pidió.
const AccessTTL = 5 * time.Minute

// Claims son las reclamaciones de un token de acceso JWT (RFC 9068) para jigd.
type Claims struct {
	Iss      string `json:"iss"`
	Sub      string `json:"sub"`
	Aud      string `json:"aud"`
	Exp      int64  `json:"exp"`
	Iat      int64  `json:"iat"`
	Nbf      int64  `json:"nbf,omitempty"`
	Jti      string `json:"jti"`
	ClientID string `json:"client_id"`
	// Scope es una cadena separada por espacios de `proyecto:operación` (jig:read, jig:note, jig:land, jig:approve).
	Scope string `json:"scope"`
	// ProjectID ata cada proyecto del alcance al que jig tiene hoy con ese nombre (`{nombre: uuid}`, así y de ninguna otra forma).
	// Lo pone Mint con lo que jighub tiene anotado; con un jig que no da identificadores no va.
	ProjectID map[string]string `json:"project_id,omitempty"`

	UID    string `json:"uid,omitempty"`    // id (uuid) de la cuenta; `sub` es su nombre, que es lo que jig muestra como agente
	Handle string `json:"handle,omitempty"` // nombre de la cuenta
	Kind   string `json:"kind,omitempty"`   // person o agent
	Human  string `json:"human,omitempty"`  // persona detrás: la propia o la responsable del agente
	// HumanID es el id (uuid) de la dueña de un runner: no cambia aunque ella cambie de nombre, así que es con lo que jig cuenta
	// las personas al confirmar una reversión. Sale siempre de la base, nunca de la petición.
	HumanID     string `json:"human_id,omitempty"`
	Responsible string `json:"responsible,omitempty"` // responsable de un agente: «user:<uuid>» u «org:<uuid>»
	// ResponsibleKind es `person` u `org`, la clase de Responsible; lo pone Mint.
	ResponsibleKind string `json:"responsible_kind,omitempty"`
	// Group es de quién es el titular para jig (JigGroup): un runner solo recibe trabajo de los proyectos de su mismo grupo y un
	// proyecto nace en el grupo de quien lo crea. Es el `group_claim` del emisor en `jigd.toml`; lo pone Mint.
	Group      string   `json:"group,omitempty"`
	RunnerName string   `json:"runner_name,omitempty"` // cómo llama jighub a un runner; jig lo apunta en lo que prueba
	Paths      []string `json:"paths,omitempty"`       // reservado: rutas o zonas permitidas
	Cnf        *Cnf     `json:"cnf,omitempty"`         // ligadura DPoP (RFC 9449)
	// Topes del agente, con los nombres que lee jig: los hace cumplir al entrar cambios. Los pone Exchanger.Caps.
	MaxChangesPerHour int `json:"max_changes_per_hour,omitempty"`
	MaxFilesPerChange int `json:"max_files_per_change,omitempty"`
	// ActAs deja declarar al autor de un cambio ajeno (`act_as` de jig). Solo lo lleva el token de una petición concreta de quien
	// entra ese cambio en un proyecto donde puede escribir, y nombra a un solo autor (internal/jigdauth).
	ActAs string `json:"act_as,omitempty"`
}

// Cnf es la confirmación de posesión: huella de la clave pública del cliente (RFC 7800, RFC 9449).
type Cnf struct {
	JKT string `json:"jkt,omitempty"`
}

// Mint firma las reclamaciones con la clave activa, si alguien responde hoy por ellas (firma.go; backer es la persona que
// responde además del titular, o uuid.Nil). Rellena `iat`, `exp` y `jti` si faltan.
func (k *Keyring) Mint(ctx context.Context, c Claims, backer uuid.UUID, now time.Time) (string, Claims, error) {
	kid, priv, err := k.Active(ctx)
	if err != nil {
		return "", c, err
	}
	if c.Iat == 0 {
		c.Iat = now.Unix()
	}
	if c.Exp == 0 {
		c.Exp = now.Add(AccessTTL).Unix()
	}
	if c.Jti == "" {
		c.Jti = uuid.NewString()
	}
	if c.Iss == "" || c.Sub == "" || c.Aud == "" || c.ClientID == "" {
		return "", c, errors.New("faltan iss, sub, aud o client_id") // idioma: no: lo leen la API o los registros
	}
	// jig supone una persona si falta `responsible_kind`. Sale del mismo valor que `responsible`, que cada emisor toma de la
	// cuenta guardada: se pone aquí para que ningún token lleve uno sin el otro.
	c.ResponsibleKind, c.Group = "", JigGroup(c.Iss, c.Responsible)
	if c.Responsible != "" {
		c.ResponsibleKind = responsibleKind(c.Responsible)
	}
	if err := k.vouched(ctx, c, backer); err != nil {
		return "", c, err
	}
	if err := readOnly(ctx, &c); err != nil {
		return "", c, err
	}
	if err := k.bindProjects(ctx, &c); err != nil {
		return "", c, err
	}
	if err := k.capToAccess(ctx, &c); err != nil {
		return "", c, err
	}
	tok, err := signEd25519(header{Typ: TypAccessToken, Kid: kid}, c, priv)
	return tok, c, err
}

// capToAccess acorta el token para que no viva más que un acceso a proyecto con fecha de la cuenta, de quien responde por ella
// o de la dueña del runner (docs/diseno/accesos-con-caducidad.md). jigd no pregunta a jighub en cada uso: es el `exp` lo que lo corta a tiempo.
func (k *Keyring) capToAccess(ctx context.Context, c *Claims) error {
	var ids []uuid.UUID
	for _, v := range []string{c.UID, c.HumanID, strings.TrimPrefix(c.Responsible, "user:")} {
		if id, err := uuid.Parse(v); err == nil && !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	at, err := k.q.NextProjectRoleExpiry(rls.Maintenance(ctx, "firmar hacia jigd: hasta cuándo valen los accesos de la cuenta"), // idioma: no: motivo para los registros
		store.NextProjectRoleExpiryParams{Ids: ids, Before: pgtype.Timestamptz{Time: time.Unix(c.Exp, 0), Valid: true}})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("caducidad de los accesos: %w", err) // idioma: no: lo leen la API o los registros
	}
	if at.Valid {
		c.Exp = min(c.Exp, at.Time.Unix())
	}
	return nil
}

// bindProjects pone en el token el identificador de jig de cada proyecto que nombra. No pregunta nada a jig.
func (k *Keyring) bindProjects(ctx context.Context, c *Claims) error {
	c.ProjectID = nil
	var names []string
	for _, s := range strings.Fields(c.Scope) {
		if name, ok := scopeProject(s); ok && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return nil
	}
	rows, err := k.q.ListJigProjectIDs(rls.Maintenance(ctx, "firmar hacia jigd: a qué proyecto de jig se ata el token"), names) // idioma: no: motivo para los registros
	if err != nil {
		return fmt.Errorf("identificadores de los proyectos de jig: %w", err) // idioma: no: lo leen la API o los registros
	}
	ids, twice := map[string]string{}, map[string]bool{}
	for _, r := range rows {
		_, seen := ids[r.JigdProject]
		twice[r.JigdProject] = twice[r.JigdProject] || seen
		ids[r.JigdProject] = r.ProjectID
	}
	for name := range twice { // dos filas que no dicen lo mismo: no se ata a ninguna; la comparación dirá cuál es
		if twice[name] {
			delete(ids, name)
		}
	}
	if len(ids) > 0 {
		c.ProjectID = ids
	}
	return nil
}

// VerifyOptions dicen qué debe cumplir un token para valer.
type VerifyOptions struct {
	Issuer   string
	Audience string
	Now      time.Time
	// JKT, si no está vacío, exige que el token esté ligado a esa clave DPoP.
	JKT string
}

// Verify valida un token de acceso contra un JWKS: firma Ed25519 con la clave de su `kid`, `typ: at+jwt`, `iss`, `aud`,
// vigencia y que no viva más de AccessTTL. Es lo que jigd debe hacer; está aquí para las pruebas y para quien integre.
func Verify(token string, jwks JWKS, o VerifyOptions) (Claims, error) {
	var c Claims
	p, err := parseJWS(token)
	if err != nil {
		return c, err
	}
	if p.hdr.Typ != TypAccessToken {
		return c, fmt.Errorf("typ %q: se esperaba %s", p.hdr.Typ, TypAccessToken) // idioma: no: lo leen la API o los registros
	}
	if p.hdr.Alg != AlgEd25519 {
		return c, fmt.Errorf("algoritmo %q no admitido", p.hdr.Alg) // idioma: no: lo leen la API o los registros
	}
	var key *JWK
	for i := range jwks.Keys {
		if jwks.Keys[i].Kid == p.hdr.Kid && p.hdr.Kid != "" {
			key = &jwks.Keys[i]
		}
	}
	if key == nil {
		return c, errors.New("kid desconocido")
	}
	pub, alg, err := key.publicKey()
	if err != nil {
		return c, err
	}
	if _, ok := pub.(ed25519.PublicKey); !ok {
		return c, errors.New("la clave no es Ed25519") // idioma: no: lo leen la API o los registros
	}
	if err := p.verify(pub, alg); err != nil {
		return c, err
	}
	if err := json.Unmarshal(p.payload, &c); err != nil {
		return c, errors.New("reclamaciones ilegibles")
	}
	now := o.Now
	if now.IsZero() {
		now = time.Now()
	}
	const skew = 30
	switch {
	case c.Iss == "" || c.Iss != o.Issuer:
		return c, errors.New("iss incorrecto")
	case c.Aud == "" || c.Aud != o.Audience:
		return c, errors.New("aud incorrecto")
	case c.Sub == "" || c.Jti == "" || c.ClientID == "":
		return c, errors.New("faltan sub, jti o client_id") // idioma: no: lo leen la API o los registros
	case c.Exp <= now.Unix()-skew:
		return c, errors.New("token vencido")
	case c.Nbf > now.Unix()+skew || c.Iat > now.Unix()+skew:
		return c, errors.New("token aún no válido") // idioma: no: lo leen la API o los registros
	case c.Exp-c.Iat > int64(AccessTTL/time.Second):
		return c, errors.New("el token vive más de 5 minutos") // idioma: no: lo leen la API o los registros
	}
	if o.JKT != "" && (c.Cnf == nil || c.Cnf.JKT != o.JKT) {
		return c, errors.New("el token no está ligado a esa clave") // idioma: no: lo leen la API o los registros
	}
	return c, nil
}
