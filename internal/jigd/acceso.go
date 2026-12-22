package jigd

import "context"

// project_access (P11): lee o fija si cualquiera puede leer un proyecto sin token. Pide la clase `admin` del proyecto
// (`project:<nombre>:admin`). jighub la usa para que la visibilidad de un proyecto (público, interno o privado) sea una sola
// cosa en los dos lados: público en jighub es público en jig; interno y privado son privado en jig.
func init() { writeOps["project_access"] = true }

// ProjectPublic dice si jigd tiene el proyecto como público.
func (c *Client) ProjectPublic(ctx context.Context, project string) (bool, error) {
	var out struct {
		Public bool `json:"public"`
	}
	err := c.Call(ctx, "project_access", map[string]any{"project": project}, &out)
	return out.Public, err
}

// SetProjectPublic fija si cualquiera puede leer el proyecto sin token. Con jigd.WithIdentity, jig registra a la persona que lo pidió.
func (c *Client) SetProjectPublic(ctx context.Context, project string, public bool) error {
	return c.Call(ctx, "project_access", map[string]any{"project": project, "public": public}, nil)
}
