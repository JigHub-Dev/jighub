package authz

// OrgCollections: crear, editar y borrar las colecciones de una organización por la API, lo que en la web pide OrgSettings
// (un dueño). Es de TokenMarked: un token lo lleva solo si la persona lo marca.
const OrgCollections Action = "org.collections"

func init() { orgMin[OrgCollections] = orgMin[OrgSettings] }
