package jigd

import "context"

// project_access (P11): lee o fija si cualquiera puede leer un proyecto sin token. Pide la clase `admin` del proyecto
// (`project:<nombre>:admin`). jighub la usa para que la visibilidad de un proyecto (público, interno o privado) sea una sola
// cosa en los dos lados: público en jighub es público en jig; interno y privado son privado en jig.
func init() { writeOps["project_access"] = true }

// ProjectPublic dice si jigd tiene el proyecto como público.
func (c *Client) ProjectPublic(ctx context.Context, project string) (bool, error) {
	public, _, err := c.ProjectAccess(ctx, project)
	return public, err
}

// ProjectAccess es ProjectPublic con `public_project` (jig 309): si el servidor que hospeda dice que el proyecto es público,
// cosa que no abre ninguna lectura y solo cuenta para el aviso de un secreto en `land`. publicProject es nil con un jig que
// no lo conoce.
func (c *Client) ProjectAccess(ctx context.Context, project string) (public bool, publicProject *bool, err error) {
	var out struct {
		Public        bool  `json:"public"`
		PublicProject *bool `json:"public_project"`
	}
	err = c.Call(ctx, "project_access", map[string]any{"project": project}, &out)
	return out.Public, out.PublicProject, err
}

// SetProjectPublic fija si cualquiera puede leer el proyecto sin token. Con jigd.WithIdentity, jig registra a la persona que lo pidió.
func (c *Client) SetProjectPublic(ctx context.Context, project string, public bool) error {
	return c.Call(ctx, "project_access", map[string]any{"project": project, "public": public}, nil)
}

// SetProjectAccess es SetProjectPublic fijando a la vez `public_project`. Un jig anterior ignora ese dato.
func (c *Client) SetProjectAccess(ctx context.Context, project string, public, publicProject bool) error {
	return c.Call(ctx, "project_access", map[string]any{"project": project, "public": public, "public_project": publicProject}, nil)
}
