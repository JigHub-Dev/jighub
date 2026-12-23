package api_test

func init() {
	escrituras["PATCH /api/v1/projects/{org}/{project}/trunk-settings"] = struct{ api, web string }{"project.trunks", "project.settings, como el formulario de la página de troncos; con un token, además project.trunks"}
}
