---
titulo: Service status
resumen: The page that says whether jighub is working and the incidents written by whoever administers it.
grupo: Empezar
orden: 20
---

The page `/estado-del-servicio` can be seen without signing in. It says whether the web, the code engine and the background jobs respond, the open incidents and those closed in the last 90 days. The check is repeated at most every 30 seconds.

It shows no versions, addresses, error messages, accounts or projects, nor who wrote each incident.

## Following it

- **Atom feed**: `/estado-del-servicio/incidentes.atom` has one entry for each text published about an incident. If the page is withdrawn, it does not exist.
- **By email**, if the installation can send it: type your address on the status page and open the confirmation link you get, which is valid for one day. Until you confirm you are not subscribed. The response is the same whether or not the address is subscribed, and requests are capped.
- **Unsubscribe**: every email carries a link that deletes your address, without signing in. The only thing kept about you is the address you confirmed.

Whoever administers the installation sees how many addresses there are, not which ones.

## If you administer the installation

In **Administration, Status**:

- **Publish or withdraw the page.** On your own installation it starts off; in the cloud, published. When off, the address responds as if it did not exist.
- **Open an incident** with a title, the affected part and what is happening.
- **Post updates** and **close it** when it is over.

Every change is recorded in the audit log. The texts are plain and anyone can read them: do not put addresses, machine names or anyone's data. With the installation in read-only mode, incidents cannot be written.

## Without going to the web

- From the terminal: `jh instalacion estado` (with `publicar` or `retirar`) and `jh instalacion incidente abrir "Title" --texto "…" --parte web`,
  `jh instalacion incidente nota <id> --texto "…"` and `jh instalacion incidente cerrar <id>`.
- For agents: the MCP tools `instance_status_page`, `set_instance_status_page`, `open_service_incident` and
  `update_service_incident`.
- In the API: `GET` and `PUT /api/v1/instance/status-page`, and `POST …/incidents` and `…/incidents/{id}`.

It requires the account of whoever administers the installation, with a token not limited to projects or organizations that
has `instance.manage`.
