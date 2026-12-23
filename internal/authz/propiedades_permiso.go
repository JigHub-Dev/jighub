package authz

// OrgProperties: definir las propiedades de los proyectos de una organización por la API o jh; en la web es lo que ya pide
// OrgSettings. Es de TokenMarked: un token lo lleva solo si la persona lo marca.
const OrgProperties Action = "org.properties"

func init() { orgMin[OrgProperties] = orgMin[OrgSettings] }
