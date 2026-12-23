package main

import (
	"jighub/internal/config"
	"jighub/internal/db"
	"jighub/internal/secretbox"
	"jighub/internal/webhooks"
)

// pasosDeMigracion son los cambios de datos que corren con las migraciones porque necesitan la clave maestra. La clave no se
// genera aquí: si la base ya tiene webhooks, una nueva no sería la suya.
func pasosDeMigracion(cfg config.Config) []db.Paso {
	return []db.Paso{webhooks.PasoDirecciones(func() ([]byte, error) { return secretbox.LoadExistingMasterKey(cfg.SecretKey, cfg.DataDir) })}
}
