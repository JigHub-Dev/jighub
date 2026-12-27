---
titulo: Send the audit log to your security system
resumen: Splunk, Datadog, your own server or an S3 bucket receive every new audit log entry.
grupo: Cuentas y permisos
orden: 24
---

## Who sets it up

An **organization owner** sends their organization's audit log from **Sign-in & security > Audit log**, with the **Streaming** button. Whoever **administers the installation** can send that of all of jighub from the Administration audit log, with the same button. Each change asks you to confirm it is you. There is room for 3 destinations per organization and 3 for the installation.

What happens **from the moment you create the destination** is sent. Earlier entries are downloaded from the audit log page (in an organization, **Sign-in & security > Audit log**; CSV or JSON Lines).

That of the whole installation can also be read and downloaded by whoever administers it without going to the web: `jh instalacion auditoria` and
`jh instalacion auditoria exportar --csv`, the MCP tool `instance_audit_log` or `GET /api/v1/instance/audit-log`, with an
unrestricted token that has `instance.manage` and `org.audit.read` checked.

## What arrives

Each entry has the same fields as the JSON Lines export: `id`, `at`, `org`, `actor`, `actor_kind`, `action`, `resource_kind`, `resource_id`, `result`, `ip`, `detail` and, if any, `on_behalf_of` and `token_id`. It also has `uid`, which never changes.

**It can arrive twice.** If your receiver stores a batch and the confirmation gets lost on the way, jighub sends it again. Remove duplicates by `uid`.

Batches go out one at a time, oldest first. An entry that took a while to be stored can go out in the batch after later ones: sort by `at`.

**Splunk and Datadog.** jighub follows their guides and has been tested against receivers that imitate them, not against the real services. Use **Send test** and check in your system that the event arrived.

## Splunk

1. In Splunk, create an HTTP Event Collector token, **without** indexer acknowledgment.
2. In jighub choose **Splunk (HEC)**, put `https://tu-splunk:8088/services/collector/event` as the address and the token in **Receiver token**.

It arrives with `source` `jighub`, `sourcetype` `jighub:audit` and the time of the entry in `time`.

## Datadog

1. Create an API key in Datadog.
2. In jighub choose **Datadog**, put the log intake address of your site (for example `https://http-intake.logs.datadoghq.eu/api/v2/logs`) as the address and the API key in **Receiver token**.

It arrives with `ddsource` and `service` `jighub`, and the entry inside the `jighub` attribute. The time Datadog gives the log is the arrival time, because Datadog discards what is dated more than 18 hours ago. The time of the entry is in `jighub.at`.

## Your own server

Choose **JSON Lines**. Each request is a POST with one entry per line (`application/x-ndjson`) and the `Jighub-Batch-Id` header, the same in retries of the same batch. If you set a token, it goes in `Authorization: Bearer`.

Answer with a 2xx status once you have stored it. Any other response is retried with the same batch. A 410 pauses the destination. Redirects are not followed.

## Checking the signature

Every HTTPS request is signed with the key that jighub shows you only once when you create the destination:

`Jighub-Signature: t=<seconds>,v1=<hex>`

`v1` is HMAC-SHA256 of `<t>.<body>` with the key. Compute it over the body as it arrives and reject timestamps older than 5 minutes. It is the same scheme as [webhooks](/api/#webhooks). Splunk and Datadog do not check it: there the token protects.

## S3 bucket

AWS S3 and compatible stores (R2, MinIO) work. You need the endpoint (just the server), the bucket, the region and an access key that can write objects (`s3:PutObject`) under the prefix. It does not need to read or delete.

Each batch is an object `<prefix>audit/YYYY/MM/DD/<first>-<last>-<count>.jsonl`, with one entry per line. A retry writes the same object. The test leaves an object in `<prefix>jighub-prueba/`.

## If it fails

The stream waits longer and longer between attempts: 30 seconds, 2 minutes, 8, 32, and so on up to 6 hours. The destination's page shows the last error, how much is pending and the delay.

After **24 hours** of failing, the destination is **paused** and whoever administers it gets a notification in their inbox. New entries keep being noted and, when you press **Resume streaming**, it carries on from where it stopped. If your plan limits how many days of audit log can be consulted, what has fallen outside that period is not sent, and the page says how many entries it was.

Turning a destination off does the same as pausing: it keeps what is pending. Removing it discards it.

If you create, change, turn off or remove a destination, the other owners get a notification.

Each destination keeps up to **50,000 events** pending. Past that, the oldest is discarded, and not silently: the destination's page says how many there were and from which dates, whoever administers it gets a notification and it is recorded in the audit log. What was discarded is not sent, but it can be recovered with the **audit log export** by choosing those dates (each download holds up to 100,000 rows; if there are more, split the period). The export's `id` is the number that goes in the `uid` of each event sent.

## What it does not do

It does not send earlier history, does not filter by type of entry, does not use AWS roles and deletes nothing from your bucket. The [API](/api/) only lets you read the status of the destinations.
