package rotarsecreto

import (
	"context"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	"jighub/internal/onboarding"
	"jighub/internal/secretbox"
)

// Abre dice si hay algo cifrado en la base y si alguna de las claves abre al menos un valor. No cambia nada ni pide que
// abra todo (eso es Comprobar): sirve para saber si una clave es la de esta instalación. Vale con el esquema de una
// versión anterior.
func Abre(ctx context.Context, tx pgx.Tx, claves [][]byte) (hay, abre bool, err error) {
	existe, err := cifradas(ctx, tx)
	if err != nil {
		return false, false, err
	}
	for _, c := range columnas {
		if !existe[c.tabla+"."+c.nombre] {
			continue
		}
		con, abierto, err := c.abreAlguno(ctx, tx, claves)
		if err != nil {
			return false, false, fmt.Errorf("%s.%s: %w", c.tabla, c.nombre, err)
		}
		hay = hay || con
		if abierto {
			return true, true, nil
		}
	}
	return hay, false, nil
}

// abreAlguno recorre la columna hasta el primer valor que abra alguna de las claves.
func (c columna) abreAlguno(ctx context.Context, tx pgx.Tx, claves [][]byte) (hay, abre bool, err error) {
	ids := strings.Split(c.ids, ",")
	for i := range ids {
		ids[i] += "::text"
	}
	filtro := ""
	if c.donde != "" {
		filtro = " AND " + c.donde
	}
	rows, err := tx.Query(ctx, fmt.Sprintf("SELECT ARRAY[%s], %s FROM %s WHERE octet_length(%s) > 0%s",
		strings.Join(ids, ", "), c.nombre, c.tabla, c.nombre, filtro))
	if err != nil {
		return false, false, err
	}
	defer rows.Close()
	for rows.Next() {
		var id []string
		var cifrado []byte
		if err := rows.Scan(&id, &cifrado); err != nil {
			return false, false, err
		}
		hay = true
		aad, err := c.aad(id)
		if err != nil {
			return false, false, err
		}
		for _, k := range claves {
			if c.derivada {
				k = onboarding.TokenKey(k)
			}
			if _, err := secretbox.OpenStrict(k, aad, cifrado); err == nil {
				return true, true, nil
			}
		}
	}
	return hay, false, rows.Err()
}
