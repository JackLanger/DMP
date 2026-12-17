# FileServer setup

FileServer has no user authentication. [SecretService](../SecretService/README.md)
authenticates requests and proxies them to FileServer on a private network.
**All authenticated users have access to all files and transfers**; per-user
and group file permissions are not implemented.

**Never expose FileServer directly.** Anyone with network access to FileServer,
including the host and other containers on its private network, can access all
files without credentials. Standalone and other deployments must enforce
equivalent network isolation, including for any non-HTTP listeners.

Copy `.env.example` to `.env` in this directory and keep it private. Set
`VERSION` to the version in `VERSION`, generate two distinct random secrets
of at least 32 characters for `SECRET_ADMIN_SECRET` and
`SECRET_SERVICE_CREDENTIAL`, and provide the absolute paths for the SecretService
certificate, private key, CA certificate and persistent database directory.
The server certificate must include `secretservice` in its DNS subject
alternative names for Docker and the hostname or IP clients use to reach it.
The SecretService container runs as UID 65532: the database directory must be
writable and the certificate and private key readable by that user. Restrict
the permissions and back up the account database securely.

Build the FileServer JAR, then run `docker compose up -d --build` from this
directory. This builds SecretService locally, publishes its TLS port 8443, and
keeps FileServer on an internal network. Clients use the SecretService origin
for both account APIs and existing `/files` paths. Configure
`SECRET_ALLOWED_ORIGINS` for browser clients. For direct runs, set SecretService
`FILESERVER_UPSTREAM_URL` to the private FileServer HTTP(S) origin and protect
FileServer using a firewall or an isolated network; starting FileServer with
`./gradlew bootRun` alone does not provide that protection.

Users sign in directly to SecretService using `POST /v1/login`; each FileServer
request must include `X-User: <username>` and
`Authorization: Bearer <accessToken>`. Access tokens last 15 minutes; refresh
and logout are provided by SecretService. The gateway checks each file request
and responds with 401 for invalid credentials, 503 if validation is unavailable,
or 502 if FileServer is unavailable. The service credential is private and is
never sent by users. Trust the SecretService certificate on each client.

## Published containers

Pushes to `main` build and test FileServer and SecretService, then publish AMD64
and ARM64 images to `ghcr.io/jacklanger/dmp/fileserver` and
`ghcr.io/jacklanger/dmp/secretservice`, respectively, with `latest` and
commit-SHA tags. The workflows publish images only; they do not automatically
update a running server. Package visibility is managed in GitHub Packages. If
either package is private, authenticate Docker to `ghcr.io` with a GitHub token
that can read the package before pulling.

Compose uses the published images with `--no-build`. Set `FILESERVER_IMAGE_TAG`
and `SECRETSERVICE_IMAGE_TAG` to select tags; both default to `latest`. Keep
the persistent data and Caddy volumes when updating.

Metadata is stored in SQLite at `data/metadata.db` relative to the application
working directory. For a direct run, set the `FILESERVER_DATABASE_PATH`
environment variable to use another file; the parent directory is created
automatically. In Compose, the database and archives both live inside
`/app/data`, backed by `FILE_SERVER_DATA` on the host. Use a persistent local
filesystem with permissions for the container, and back up the database together
with the archives while FileServer is stopped so they remain consistent.

The SQLite database starts empty; existing MongoDB metadata is not imported.
Existing archive files are not deleted, but they will not be accessible
through the API without their metadata. Preserve any old MongoDB volumes and
archives if that data may be needed. An old MongoDB container may remain as a
Compose orphan; stop it separately after confirming it is no longer needed.

## HTTPS on a local network

The optional HTTPS override uses Caddy as a reverse proxy with its own local
certificate authority (CA). It leaves the default development Compose setup
unchanged. Use a stable IP address for the Raspberry Pi, such as a DHCP
reservation, and set `FILESERVER_HTTPS_HOST` in `.env` to that IP
address or a local hostname resolving to it. Do not include a scheme or port.
If you use a hostname, configure DNS or hosts files on each client.

Set `FILE_SERVER_DATA` to an appropriate persistent host directory for the
database and archives; if unset, it defaults to `./FileServer/data` relative to
this directory.

Provision the SecretService image, certificates, persistent data and `.env` on
the target host. Run from the directory containing both Compose files:

```sh
docker compose -f compose.yaml -f compose.https.yaml up -d --no-build
```

Compose pulls the FileServer, SecretService and Caddy images as needed. This
override requires Docker Compose 2.24.4 or newer for `!reset` and inline
configs. It removes the host port mapping for SecretService and exposes Caddy
on ports 80 and 443.
Use `https://<FILESERVER_HTTPS_HOST>` for both account and file APIs; port 80
redirects to HTTPS. Ensure those ports are available and restrict network
access with the host firewall as appropriate. Caddy verifies SecretService's
certificate using `SECRET_SERVICE_CA`; the certificate must include
`secretservice` in its DNS subject alternative names.

Caddy stores its CA and certificates in the `caddy_data` Docker volume. After
startup, export its **public root certificate** on the Pi:

```sh
docker compose -f compose.yaml -f compose.https.yaml exec -T caddy \
  cat /data/caddy/pki/authorities/local/root.crt > fileserver-local-root.crt
```

Transfer this certificate to each client over a trusted channel, verify its
fingerprint, and install it in the trust store used by that client or browser.
To obtain the SHA-256 fingerprint on the Pi, run:

```sh
openssl x509 -in fileserver-local-root.crt -noout -fingerprint -sha256
```

Communicate that fingerprint to each client separately over a trusted channel.
Copy `scripts/install-fileserver-ca.sh` to Linux or macOS clients, or
`scripts/install-fileserver-ca.ps1` to Windows clients, along with the public
certificate. From the directory containing the copied files, use the fingerprint
obtained from the Pi (not one supplied with an untrusted certificate):

```sh
# Fedora/RHEL, Debian/Ubuntu, Arch, openSUSE, or macOS
bash install-fileserver-ca.sh fileserver-local-root.crt 'AA:BB:...'
```

```powershell
# Windows PowerShell, for the current user
.\install-fileserver-ca.ps1 .\fileserver-local-root.crt 'AA:BB:...'
```

Replace `AA:BB:...` with the complete SHA-256 fingerprint. The scripts reject
fingerprint mismatches before changing trust. Linux and macOS installations
require administrator privileges; Windows installs into the current user's root
store. Restart the browser if needed. Some browsers may use a separate trust
store and require importing the certificate there too. Trusting a CA allows it
to authenticate other sites as well, so only install a CA you control.

For a one-off check without installing it, use
`curl --cacert fileserver-local-root.crt https://<FILESERVER_HTTPS_HOST>/`.
An HTTP authentication response also confirms the TLS connection succeeded.
Do not distribute the CA private key. Protect and back up the Caddy data
volume: deleting or replacing it changes the CA and requires clients to trust
the new root. Never remove the volumes when stopping the deployment.

If you change from an IP address to a hostname, update
`FILESERVER_HTTPS_HOST`, recreate the stack with the same command, and use
the new hostname in the client. The hostname must resolve on the client; the
existing CA remains trusted as long as its data volume is retained.

## Uploads

The HTTP server uses WebFlux. SQLite metadata operations and blocking ZIP and
filesystem operations run off the event loop; multipart transfers and
downloads are streamed reactively.
`ARCHIVE_UPLOAD_DIR` selects the archive directory, and `ARCHIVE_WORKERS`
controls the number of archive I/O workers. `ARCHIVE_BUFFER_SIZE` sets the
maximum size handled as a completed buffered upload (default `10MB`); larger
requests use resumable transfer state.

Archive storage uses ordered `ArchiveStorageStrategy` implementations. The
default strategy stores each file as a single-entry `.zip`; existing archives
remain readable. Additional strategies can select inputs and provide their own
unique filename extension, encoding, content comparison, and decoding. Keep the
ZIP strategy registered when adding formats so previously stored files remain
accessible. The current HTTP upload and download APIs still represent individual
files; directory ingestion and browsing require separate API support.

Uploads use the same `POST /files` endpoint for JSON transfer initiation and
multipart file uploads. Multipart requests contain `file` and JSON `metadata`
parts. Include `size` in metadata if the file part has no `Content-Length`;
large multipart requests also require a SHA-256 `checksum`. The gateway requires
the user and bearer token headers; cookie sessions and CSRF tokens are not used.
Metadata must include `fileType`: `FILE`, `DIRECTORY`, or `ARCHIVE`
(case-insensitive). These are classifications, not MIME types; existing
metadata and in-progress transfers are migrated as `FILE`. Multipart file parts
are limited to 100 MiB by default; set
`FILESERVER_MULTIPART_MAX_DISK_USAGE_PER_PART` (for example, `1GB`) to change
the limit. Compose and Gradle `bootRun` also read it from
`.env`; set it in the run configuration for direct IDE runs. The
disk limit must be at least the multipart in-memory threshold (256 KiB by
default). Multipart requests exceeding a size limit receive HTTP 413.
The former SOAP starter was removed because it selected Spring MVC;
there are currently no SOAP endpoints in FileServer.

### File events

Set `COCAINE_KAFKA_BROKERS` to a comma-separated list of Kafka bootstrap
addresses reachable by FileServer to enable Cocaine events. In Compose the
brokers must be reachable on the private backend network. With the setting
unset FileServer runs without publishing events.

After a buffered upload is saved, or a resumable upload is completed for the
first time, FileServer publishes `file.uploaded`. It publishes `file.deleted`
after the archive and metadata have been deleted. The payload is the file
metadata UUID as UTF-8 text, the publisher/key is `fileserver`, and the
`dmp-event-id` header contains an event UUID. Both topics may have multiple
partitions; no ordering between topics is guaranteed.

Publishing is best effort: failures are logged and do not roll back file
operations. There is no durable outbox, so events may be lost during broker
outages or process termination. Consumers should tolerate duplicate events.
This mechanism is not an audit log.

CORS is handled by SecretService. Set `SECRET_ALLOWED_ORIGINS` to a
comma-separated list of exact trusted frontend origins (for example,
`https://portal.example.com`); the Compose example lists local Vite and Tauri
origins. Point the portal's FileServer URL to the gateway HTTPS origin.
The portal's download function accepts an access token, but the portal does not
yet provide a sign-in UI or refresh flow. Use the API or scripts until those
client features are implemented. The legacy portal configuration still has a
password field; FileServer no longer uses it.

## Resumable transfers

See [TRANSFER-API.md](../wiki/FileServer/TRANSFER-API.md) for the complete protocol and a Node.js
upload and resume example.

For uploads that may be interrupted or exceed `ARCHIVE_BUFFER_SIZE`, initiate
the upload with `POST /files` and JSON containing `filename`, `size`, `sha256`
(hexadecimal SHA-256 of the complete file), `description`, `fileType`, and `tags`.
The response includes a stable `transferId`, `offset`, and `length`. Persist the
transfer ID on the client and query `GET` or `HEAD
/files/transfers/{transferId}` after reconnecting to recover the current
`Upload-Offset`.

To upload a local file, run `.\scripts\create-transfer.ps1 <file>` in
PowerShell (or `powershell -File scripts\create-transfer.ps1 <file>` in cmd).
It creates a session, prints its transfer ID, uploads chunks, and completes
the transfer. To resume an interrupted upload, run the same command with
`-TransferId <id>`; use the same local file, whose checksum is verified when
the transfer completes. Set `FILESERVER_USER` and `FILESERVER_ACCESS_TOKEN`
in the environment before running the scripts. Tokens expire after 15 minutes;
if a transfer outlasts its token, obtain a new one and resume with the transfer
ID. The Bash script `bash scripts/create-transfer.sh <file>` requires
Python 3.8 or later and currently only creates a session; send its chunks and
complete it separately.

The scripts default to `https://localhost:8443`. Set `FILESERVER_URL` for the
Bash scripts and `post-upload.ps1`, or pass `-ServerUrl` to
`create-transfer.ps1`, to use another gateway origin. Configure the client
system or curl to trust the gateway's CA before using them.

Send chunks as `PATCH /files/transfers/{transferId}` with
`Content-Type: application/octet-stream` and a `Content-Range` header such as
`bytes 0-262143/900000`. Chunks must be sequential and at most 256 KiB. A retry
of an already accepted range is acknowledged only when its bytes match the
stored content; conflicting retries and offsets receive `409 Conflict`. Once
the full file is present, `POST /files/transfers/{transferId}/complete`
verifies the declared checksum and stores the archive under the transfer ID. The completion response
uses the same `StoredFile` shape as buffered uploads.
Metadata is recorded when the transfer starts, and the file becomes
downloadable after completion. Repeating completion returns the same stored-file
result. `DELETE /files/transfers/{transferId}` abandons the session and removes its
pending metadata.

Partial chunks and checkpoints are stored under `.transfers` in the archive
directory, so sessions survive FileServer restarts. `ARCHIVE_TRANSFER_EXPIRY`
sets the inactivity lifetime (default `PT24H`); expired sessions are removed
periodically according to `ARCHIVE_TRANSFER_CLEANUP_INTERVAL` (default one
hour). Completed document archives are not removed when their transfer
checkpoint expires.

Downloads from `GET /files/{id}/download` support one HTTP byte range and return
`206 Partial Content`, `Content-Range`, and `Accept-Ranges`. The response ETag
is the SHA-256 of the uncompressed document content, allowing clients to use
`If-Range` when resuming; a changed validator falls back to a full `200`
response. Invalid or unsatisfiable ranges return `416 Range Not Satisfiable`.
