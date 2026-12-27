// Package rotarsecreto vuelve a cifrar con otra JIGHUB_SECRET_KEY todo lo que jighub guarda cifrado con ella, en una sola
// transacción: o cambia todo o no cambia nada (jighub admin rotar-secreto). Con jighub parado (Rotar), o en marcha si ya
// arrancó con la clave nueva y con la anterior en JIGHUB_SECRET_KEY_ANTERIOR (RotarEnMarcha).
package rotarsecreto

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/onboarding"
	"jighub/internal/secretbox"
)

// ErrYaCambiada: todo lo cifrado abre ya con la clave nueva.
var ErrYaCambiada = errors.New("todo está cifrado ya con la clave nueva: ponla en JIGHUB_SECRET_KEY y arranca jighub") // idioma: no: lo lee quien opera el servidor

// columna es un sitio con datos cifrados: con qué columnas se identifica la fila y con qué clave y dato asociado lo escribe
// jighub. Una columna cifrada nueva va aquí (y en deploy/linux/ayudas.py); la prueba TestNoFaltaNingunaColumna lo exige.
type columna struct {
	tabla, nombre string
	ids           string // columnas que entran en el dato asociado, separadas por coma
	derivada      bool   // la clave de internal/onboarding en lugar de la maestra
	aad           func(ids []string) (string, error)
	donde         string // qué filas cuentan; vacío, todas
}

func con(prefijo string) func([]string) (string, error) {
	return func(ids []string) (string, error) { return prefijo + ids[0], nil }
}

func filaUUID(nombre string) func([]string) (string, error) {
	return func(ids []string) (string, error) {
		id, err := uuid.Parse(ids[0])
		if err != nil {
			return "", err
		}
		if nombre != "" {
			id = uuid.NewSHA1(id, []byte(nombre))
		}
		return string(id[:]), nil
	}
}

func auditoria(que string) func([]string) (string, error) {
	return func(ids []string) (string, error) { return "audit-stream:" + ids[0] + ":" + que, nil }
}

var columnas = []columna{
	// Las claves de firma que ya no se publican no se borran y nadie las vuelve a abrir: si alguna quedó cifrada con otra clave
	// (un arranque con la que no era), no puede frenar la rotación para siempre.
	{tabla: "signing_keys", nombre: "private_wrapped", ids: "kid", aad: con(""), donde: "(drop_at IS NULL OR drop_at > now())"},
	{tabla: "installation_keys", nombre: "sealed", ids: "name", aad: con("instalacion:")},
	{tabla: "api_idempotency_keys", nombre: "response_sealed", ids: "id", aad: con("idempotencia:")},
	{tabla: "user_totp", nombre: "secret_sealed", ids: "user_id", aad: con("totp:")},
	{tabla: "webhooks", nombre: "secret_sealed", ids: "id", aad: func([]string) (string, error) { return "webhook-secret", nil }},
	{tabla: "webhooks", nombre: "previous_secret_sealed", ids: "id", aad: func([]string) (string, error) { return "webhook-secret", nil }},
	{tabla: "webhooks", nombre: "url_sealed", ids: "id", aad: con("webhook-url:")},
	{tabla: "webhooks", nombre: "token_sealed", ids: "id", aad: con("webhook-token:")},
	{tabla: "sso_connections", nombre: "client_secret_sealed", ids: "id", aad: con("sso:")},
	{tabla: "sso_connections", nombre: "saml_sp_key_sealed", ids: "id", aad: con("sso-saml:")},
	{tabla: "sso_connections", nombre: "saml_sp_next_key_sealed", ids: "id", aad: con("sso-saml:")},
	{tabla: "migrations", nombre: "token_sealed", ids: "id", aad: con("migracion:")},
	{tabla: "account_imports", nombre: "token_sealed", ids: "id", aad: con("tanda:")},
	{tabla: "task_secrets", nombre: "sealed", ids: "project_id,name",
		aad: func(ids []string) (string, error) { return "task-secret:" + ids[0] + ":" + ids[1], nil }},
	{tabla: "task_runs", nombre: "delivered", ids: "id", aad: con("task-run:")},
	{tabla: "audit_streams", nombre: "secret_sealed", ids: "id", aad: auditoria("secret")},
	{tabla: "audit_streams", nombre: "previous_secret_sealed", ids: "id", aad: auditoria("secret")},
	{tabla: "audit_streams", nombre: "token_sealed", ids: "id", aad: auditoria("token")},
	{tabla: "project_imports", nombre: "token_sealed", ids: "id", derivada: true, aad: filaUUID("")},
	{tabla: "project_imports", nombre: "ssh_key_sealed", ids: "id", derivada: true, aad: filaUUID("ssh")},
	{tabla: "project_mirrors", nombre: "token_sealed", ids: "id", derivada: true, aad: filaUUID("")},
	{tabla: "project_push_mirrors", nombre: "token_sealed", ids: "id", derivada: true, aad: filaUUID("")},
	{tabla: "project_mirrors", nombre: "hook_sealed", ids: "id", derivada: true, aad: filaUUID("webhook")},
	{tabla: "project_deploy_keys", nombre: "key_sealed", ids: "project_id", derivada: true, aad: filaUUID("ssh")},
}

// Informe es lo que se hizo (o, al comprobar, lo que hay).
type Informe struct {
	Secretos  int   // valores cifrados que abre la clave
	YaNuevos  int   // al cambiarla, los que ya estaban cifrados con la nueva
	Telefonos int64 // suscripciones de avisos del teléfono borradas: su clave sale de la maestra
}

// Comprobar dice si la clave abre todo lo cifrado. No cambia nada.
func Comprobar(ctx context.Context, tx pgx.Tx, clave []byte) (Informe, error) {
	return recorrer(ctx, tx, clave, nil, false)
}

// Rotar cifra con nueva todo lo que abre vieja. El que llama confirma la transacción solo si no hay error.
func Rotar(ctx context.Context, tx pgx.Tx, vieja, nueva []byte) (Informe, error) {
	in, err := recorrer(ctx, tx, vieja, nueva, false)
	if err != nil {
		return in, err
	}
	return olvidarTelefonos(ctx, tx, in)
}

// RotarEnMarcha cifra con nueva lo que siga cifrado con vieja mientras jighub, que ya escribe con nueva, atiende. Que haya
// valores de las dos es lo normal; que alguno no lo abra ninguna, no, y entonces no cambia nada. Se puede repetir.
func RotarEnMarcha(ctx context.Context, tx pgx.Tx, vieja, nueva []byte) (Informe, error) {
	in, err := recorrer(ctx, tx, vieja, nueva, true)
	if err != nil || in.Secretos == 0 {
		return in, err
	}
	return olvidarTelefonos(ctx, tx, in)
}

// olvidarTelefonos borra las suscripciones de avisos si la clave a la que están atadas todavía sale de la maestra: guardada
// (internal/llaves), solo se vuelve a cifrar y siguen valiendo.
func olvidarTelefonos(ctx context.Context, tx pgx.Tx, in Informe) (Informe, error) {
	var hay bool
	if err := tx.QueryRow(ctx, "SELECT to_regclass('push_devices') IS NOT NULL").Scan(&hay); err != nil || !hay {
		return in, err
	}
	if err := tx.QueryRow(ctx, "SELECT to_regclass('installation_keys') IS NOT NULL").Scan(&hay); err != nil {
		return in, err
	}
	if hay {
		if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM installation_keys WHERE name = 'avisos-telefono')").Scan(&hay); err != nil || hay {
			return in, err
		}
	}
	tag, err := tx.Exec(ctx, "DELETE FROM push_devices")
	in.Telefonos = tag.RowsAffected()
	return in, err
}

// cifradas son las columnas de la base cuyo nombre dice que guardan algo cifrado.
func cifradas(ctx context.Context, tx pgx.Tx) (map[string]bool, error) {
	rows, err := tx.Query(ctx, `SELECT table_name || '.' || column_name FROM information_schema.columns
		WHERE table_schema = current_schema() AND data_type = 'bytea'
		AND (column_name LIKE '%sealed' OR column_name LIKE '%wrapped' OR column_name = 'delivered')`)
	if err != nil {
		return nil, err
	}
	nombres, err := pgx.CollectRows(rows, pgx.RowTo[string])
	hay := map[string]bool{}
	for _, n := range nombres {
		hay[n] = true
	}
	return hay, err
}

// recorrer abre todo lo cifrado. mezcla: que unos valores estén con vieja y otros con nueva es lo esperado.
func recorrer(ctx context.Context, tx pgx.Tx, vieja, nueva []byte, mezcla bool) (Informe, error) {
	var in Informe
	hay, err := cifradas(ctx, tx)
	if err != nil {
		return in, err
	}
	conocidas := map[string]bool{}
	for _, c := range columnas {
		conocidas[c.tabla+"."+c.nombre] = true
	}
	for n := range hay {
		if !conocidas[n] {
			return in, fmt.Errorf("la base tiene una columna cifrada que este jighub no conoce (%s): usa el binario de la versión instalada; no se cambió nada", n) // idioma: no: lo lee quien opera el servidor
		}
	}
	noAbren, yaNuevas := []string{}, 0
	for _, c := range columnas {
		if !hay[c.tabla+"."+c.nombre] { // esquema anterior a esa función
			continue
		}
		n, ya, err := c.recorrer(ctx, tx, vieja, nueva)
		if err != nil {
			return in, fmt.Errorf("%s.%s: %w", c.tabla, c.nombre, err)
		}
		in.Secretos += n
		yaNuevas += ya
		if n == -1 {
			noAbren = append(noAbren, c.tabla+"."+c.nombre)
			in.Secretos++
		}
	}
	switch {
	case len(noAbren) > 0:
		return in, fmt.Errorf("la clave no abre lo guardado en %s: no se cambió nada", strings.Join(noAbren, ", ")) // idioma: no: lo lee quien opera el servidor
	case mezcla:
		in.YaNuevos = yaNuevas
	case yaNuevas > 0 && in.Secretos == 0:
		return in, ErrYaCambiada
	case yaNuevas > 0:
		return in, fmt.Errorf("hay %d valores cifrados con la clave nueva y %d con la actual: no se cambió nada", yaNuevas, in.Secretos) // idioma: no: lo lee quien opera el servidor
	}
	return in, nil
}

// recorrer abre cada valor de la columna y, si hay clave nueva, lo vuelve a cifrar. Devuelve cuántos abrió la vieja (-1: hay
// alguno que no abre ninguna) y cuántos estaban ya con la nueva.
func (c columna) recorrer(ctx context.Context, tx pgx.Tx, vieja, nueva []byte) (abiertos, yaNuevos int, err error) {
	if c.derivada {
		vieja = onboarding.TokenKey(vieja)
		if nueva != nil {
			nueva = onboarding.TokenKey(nueva)
		}
	}
	ids := strings.Split(c.ids, ",")
	for i := range ids {
		ids[i] += "::text"
	}
	filtro := ""
	if c.donde != "" {
		filtro = " AND " + c.donde
	}
	rows, err := tx.Query(ctx, fmt.Sprintf("SELECT ctid::text, ARRAY[%s], %s FROM %s WHERE octet_length(%s) > 0%s FOR UPDATE",
		strings.Join(ids, ", "), c.nombre, c.tabla, c.nombre, filtro))
	if err != nil {
		return 0, 0, err
	}
	type fila struct {
		Ctid    string
		Ids     []string
		Cifrado []byte
	}
	filas, err := pgx.CollectRows(rows, pgx.RowToStructByPos[fila])
	if err != nil {
		return 0, 0, err
	}
	roto := false
	for _, f := range filas {
		aad, err := c.aad(f.Ids)
		if err != nil {
			return 0, 0, err
		}
		claro, err := secretbox.OpenStrict(vieja, aad, f.Cifrado)
		if err != nil {
			if _, e := secretbox.OpenStrict(nueva, aad, f.Cifrado); nueva != nil && e == nil {
				yaNuevos++
			} else {
				roto = true
			}
			continue
		}
		abiertos++
		if nueva == nil {
			continue
		}
		sellado, err := secretbox.Seal(nueva, aad, claro)
		if err != nil {
			return 0, 0, err
		}
		if _, err := tx.Exec(ctx, fmt.Sprintf("UPDATE %s SET %s = $1 WHERE ctid = $2::tid", c.tabla, c.nombre), sellado, f.Ctid); err != nil {
			return 0, 0, err
		}
	}
	if roto {
		return -1, yaNuevos, nil
	}
	return abiertos, yaNuevos, nil
}
