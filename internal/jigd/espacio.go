package jigd

import (
	"context"
	"errors"
)

// Espacio en disco (docs/PROTOCOLO.md de jig, `usage` y `project_quota`). `usage` lee cuánto ocupa un proyecto; `project_quota` le
// pone el tope que decide jighub (internal/espacio): jig no suma por persona.
func init() {
	readOnlyOps["usage"] = true
	writeOps["project_quota"] = true
	// Hablan del proyecto entero (sin `trunk`), y repetir un tope deja lo mismo.
	notRouted["usage"], notRouted["project_quota"] = true, true
	repetiblePorID["project_quota"] = true
}

// ProjectUsage es la respuesta de `usage`, en bytes.
type ProjectUsage struct {
	Project           string `json:"project"`
	Bytes             int64  `json:"bytes"` // ocupado: sueltos más paquetes
	UnreferencedBytes int64  `json:"unreferenced_bytes"`
	RecoverableBytes  int64  `json:"recoverable_bytes"`
	Changes           uint64 `json:"changes"` // la punta del tronco
	TipBytes          int64  `json:"tip_bytes"`
	QuotaBytes        *int64 `json:"quota_bytes"` // nil: sin tope
	// UploadBytes es lo subido con `blob_put` que ningún `land` ha tomado. No va en Bytes y jig lo cuenta contra el tope del
	// proyecto hasta que caduca, una hora después de la última escritura. 0 si jig no lo dice.
	UploadBytes int64 `json:"upload_bytes"`
	// Lo que jig cuenta contra el tope además de los contenidos: la copia para `git clone`, los registros y el mínimo de cada
	// archivo. UsedBytes es la suma con la que rechaza (`used_bytes`): contenidos, eso y lo que espera a un `land`.
	MirrorBytes int64 `json:"mirror_bytes"`
	RecordBytes int64 `json:"record_bytes"`
	EntryBytes  int64 `json:"entry_bytes"`
	UsedBytes   int64 `json:"used_bytes"`
}

// Billable es lo que cuenta contra el tope del dueño: UsedBytes sin lo que espera entrar, que va aparte (UploadBytes). Es la
// cuenta con la que jig rechaza; con otra más corta, el tope que jighub reparte queda por debajo de lo ocupado y no entra nada.
func (u ProjectUsage) Billable() int64 {
	return max(u.Bytes-u.UnreferencedBytes, 0) + u.MirrorBytes + u.RecordBytes + u.EntryBytes
}

// Quota es el tope puesto en jig (0: sin tope).
func (u ProjectUsage) Quota() int64 {
	if u.QuotaBytes == nil {
		return 0
	}
	return *u.QuotaBytes
}

// Usage pregunta cuánto ocupa un proyecto. Un jigd sin la operación contesta CodeOutdated.
func (c *Client) Usage(ctx context.Context, project string) (ProjectUsage, error) {
	var out ProjectUsage
	err := c.Call(ctx, "usage", map[string]any{"project": project}, &out)
	return out, err
}

// SetProjectQuota pone el tope de disco de un proyecto, en bytes; 0 lo quita. Lo decide jighub, así que va con su identidad de
// servicio aunque la petición que lo provoca sea de una persona (subir un adjunto no la hace administradora).
func (c *Client) SetProjectQuota(ctx context.Context, project string, bytes int64) error {
	var quota any
	if bytes > 0 {
		quota = bytes
	}
	return c.Call(WithIdentity(ctx, Identity{}), "project_quota", map[string]any{"project": project, "quota_bytes": quota}, nil)
}

// DeleteBackup es la copia que jig guarda de un proyecto borrado (`usage.delete_backups`). No sabe de quién era.
type DeleteBackup struct {
	Project   string `json:"project"`
	Bytes     int64  `json:"bytes"`
	CreatedMs int64  `json:"created_ms"`
	ExpiresMs *int64 `json:"expires_ms"` // nil: no caduca
}

// DeleteBackups son todas las copias de proyectos borrados que jig guarda, en una sola pregunta. known false: este jigd no las
// informa (exige `project` o no manda el campo).
func (c *Client) DeleteBackups(ctx context.Context) (copies []DeleteBackup, known bool, err error) {
	var out struct {
		DeleteBackups *[]DeleteBackup `json:"delete_backups"`
	}
	err = c.Call(WithIdentity(ctx, Identity{}), "usage", map[string]any{}, &out)
	var je *Error
	if errors.As(err, &je) && je.Code == "InvalidArgument" {
		return nil, false, nil
	}
	if err != nil || out.DeleteBackups == nil {
		return nil, false, err
	}
	return *out.DeleteBackups, true, nil
}
