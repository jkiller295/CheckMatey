<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="static/images/logo-dark.svg">
    <img src="static/images/logo-light.svg" alt="CheckMatey" width="350">
  </picture>
</p>

<h3 align="center">Shared checklists. Simpler household organisation.</h3>

<p align="center">
  <img src="https://img.shields.io/badge/version-2.0.0-202F50" alt="Version 2.0.0">
  <img src="https://img.shields.io/badge/Go-1.27.4-00ADD8?logo=go&logoColor=white" alt="Go">
  <img src="https://img.shields.io/badge/Docker-ready-2496ED?logo=docker&logoColor=white" alt="Docker">
  <img src="https://img.shields.io/badge/PWA-installable-359E9E" alt="PWA">
  <img src="https://img.shields.io/badge/license-MIT-blue" alt="MIT license">
</p>

CheckMatey is a lightweight, self-hosted checklist application for families and households. Organise shopping, chores, errands and everyday tasks together, with real-time updates across phones, tablets and desktop browsers.

Run it in a single Docker container, retain control of your data and install it as a Progressive Web App (PWA) without an app store.

## Contents

- [Quick start](#quick-start)
- [Features](#features)
- [Using CheckMatey](#using-checkmatey)
- [Install as an app](#install-as-an-app)
- [Architecture](#architecture)
- [Configuration and remote access](#configuration-and-remote-access)
- [Backup, upgrade and recovery](#backup-upgrade-and-recovery)
- [Development and testing](#development-and-testing)
- [Troubleshooting](#troubleshooting)

## Quick start

Requires Docker with Docker Compose.

```sh
git clone https://github.com/jkiller295/checklist.git
cd checklist
cp .env.example .env
docker compose config --quiet
docker compose up --build --detach --wait
```

On Windows PowerShell, use `Copy-Item .env.example .env` instead of `cp` if preferred. Do not overwrite an existing deployment's `.env` file.

Open **http://localhost:8080**, create or select a family profile, and create your first checklist.

To access the app from another device on your local network, use `http://<host-LAN-IP>:8080` and allow the published port through the host firewall as appropriate. For remote access and full PWA functionality, configure HTTPS.

> **Security:** Profile selection provides attribution, not authentication. Protect private installations with an external access-control layer before exposing them publicly.

## Features

| Feature                 | Description                                                                                                     |
| ----------------------- | --------------------------------------------------------------------------------------------------------------- |
| Shared checklists       | Create, rename, duplicate and delete lists with readable URLs and live progress indicators.                     |
| Family profiles         | Remembered name selection, stable profile IDs, renaming and creator, completer and editor attribution.          |
| Real-time collaboration | Server-Sent Events (SSE) synchronise checklist cards, items, notes and progress across active devices.          |
| Smart entry             | Suggestions from existing items, duplicate detection and transactional bulk entry of up to 100 non-blank lines. |
| Search                  | Filter the current checklist or search across lists, items and notes.                                           |
| Notes and recovery      | Editable notes, concurrent-edit conflict handling and five-second undo for individual item deletion.            |
| Personalisation         | Five palettes, light/dark appearance, compact layout and English/Vietnamese translations.                       |
| Mobile experience       | Swipe gestures, fixed entry bar, automatic scrolling to newly added items and optional screen wake lock.        |
| Installable PWA         | Home-screen installation, versioned static caching and automatic reconnection.                                  |
| Data ownership          | Persistent SQLite storage, JSON backup and restore, and compatible database migrations.                         |

## Using CheckMatey

### Profiles and appearance

Choose or create a family profile to attribute your changes. Profile settings include name, language and colour palette. Renaming a profile preserves its existing attribution.

| Palette        | Description                                             |
| -------------- | ------------------------------------------------------- |
| Ocean Blue     | Default for new profiles and first-time visitors        |
| Signature Mint | Mint-inspired palette with a navy-based dark appearance |
| Soft Lavender  | Purple accents                                          |
| Graphite       | Neutral tones                                           |
| Cherry Blossom | Pink accents                                            |

Existing saved preferences are preserved. Appearance follows the system by default and can be switched using the browser-local theme control.

### Swipe gestures

On touch devices, swipe a checklist card or an item row horizontally. Actions are evaluated on release; reversing the gesture before release can cancel or change the action.

| Gesture                 | Item row              | Checklist card                                  |
| ----------------------- | --------------------- | ----------------------------------------------- |
| Right, 20% to below 65% | Complete or reopen    | Complete all, or reopen all if already complete |
| Right, 65% or more      | Edit item             | Rename checklist                                |
| Left, 20% to below 50%  | Reveal delete action  | Reveal delete action                            |
| Left, 50% or more       | Trigger deletion flow | Trigger deletion confirmation                   |
| Below 20%               | No swipe action       | No swipe action                                 |

Percentages refer to the width of the swiped element. Empty checklists cannot be bulk-completed. Individual item deletion supports five-second undo; checklist deletion requires confirmation. Action menus remain available without gestures.

### Everyday workflow

Use the entry field for individual items or the adjacent Bulk add control for multiline entry. Suggestions can reuse existing item text and associated notes when selected. Duplicate warnings allow an explicit override. Duplicating a checklist copies item text and notes but resets completion and assigns new creator attribution.

Notes remain editable after completion. Conflicting note saves retain the local draft and require an explicit retry rather than silently overwriting another user's changes.

## Install as an app

| Platform      | Installation                                                                                        |
| ------------- | --------------------------------------------------------------------------------------------------- |
| Android       | Open in Chrome and choose **Install app** or **Add to Home screen**.                                |
| iPhone / iPad | Open in Safari, choose **Share → Add to Home Screen**, and enable **Open as Web App** when offered. |
| Desktop       | Open in Chrome or Edge and select the install icon or browser installation option.                  |

HTTPS is normally required for service workers and PWA installation; localhost is a development exception. Screen Wake Lock also requires a supported browser and secure context. Enable it from the checklist menu when needed.

### Offline and reconnection

CheckMatey is online-first. Its service worker caches versioned public static assets, not private checklist HTML, backups, mutations or SSE streams. Offline navigation displays translated reconnect guidance, and failed writes are reported rather than silently queued.

When connectivity returns, the app reconnects and fetches authoritative state. Overview cards and individual lists reconcile after reconnection, visibility changes and device wake. No manual refresh should be necessary during normal recovery.

## Architecture

```mermaid
flowchart LR
    B[Browser or installed PWA]
    T[Cloudflare edge and tunnel]
    H[Docker host published port]
    subgraph C[CheckMatey container]
        G[Go HTTP server :8080]
        V[Templates and static assets]
        E[In-process SSE broadcaster]
        G --> V
        G --> E
    end
    D[(SQLite persistent volume)]
    B <-->|Local HTTP| H
    B <-->|Remote HTTPS| T
    T <--> H
    H <-->|HTTP and SSE| G
    G <--> D
```

The database is the source of truth. After a successful database mutation, the server broadcasts a lightweight invalidation event. Other active tabs fetch server-rendered fragments and reconcile their views. Each tab has its own identity, so sessions using the same family profile still synchronise. The broadcaster is bounded and sends a heartbeat every 20 seconds.

### Technology stack

| Component    | Technology                                                      |
| ------------ | --------------------------------------------------------------- |
| Backend      | Go 1.27.4, standard `net/http` and `html/template`              |
| Database     | SQLite via go-sqlite3 1.14.53 (CGO)                             |
| Frontend     | HTMX 2.0.11, Alpine.js 3.17.6, native JavaScript and custom CSS |
| Live updates | Server-Sent Events and HTML fragments                           |
| Deployment   | Docker Compose, Alpine Linux runtime                            |
| PWA          | Web App Manifest and versioned service worker                   |

No separate API service, Redis, ORM, SPA framework or frontend build pipeline is required.

## Configuration and remote access

### Docker ports

The published host port is configurable through `.env`. The application and health check inside the container remain fixed at **8080**.

```dotenv
HOST_PORT=9876
```

The relevant Compose configuration should be:

```yaml
ports:
    - "${HOST_PORT:-8080}:8080"
environment:
    DB_PATH: /data/checklist.db
    PORT: 8080
healthcheck:
    test: ["CMD", "wget", "--spider", "-q", "http://127.0.0.1:8080/healthz"]
    interval: 30s
    timeout: 5s
    retries: 3
```

Apply port-only changes with:

```sh
docker compose config --quiet
docker compose up -d --force-recreate
```

With this example, open `http://localhost:9876`. Other containers can also use internal port 8080 provided their published host ports do not conflict.

### Cloudflare Tunnel

For Cloudflared running directly on the Docker host, configure the tunnel's published application origin as `http://localhost:9876` (or your chosen host port). If Cloudflared runs in a separate container, use a reachable host address or the CheckMatey service name on a shared Docker network instead of that container's localhost.

Preserve streaming for `/events` and respect private-response cache controls. Do not cache personalised HTML, mutations, backups or the service worker at the edge.

### Security

Anyone who can reach the application can select or create profiles, modify shared data and access backups. Use Cloudflare Access or another appropriate external authentication layer for private deployments. Restrict direct origin access so it cannot bypass that protection. Keep backup files private. CheckMatey does not configure external authentication or tunnel policies automatically.

## Backup, upgrade and recovery

The default database is `/data/checklist.db`, stored in the persistent Compose volume `checklist-data:/data`. SQLite uses WAL, foreign keys and a busy timeout. Schema version 2 preserves existing IDs, timestamps, notes and completion state without inventing historical attribution.

JSON version 2 exports include lists, items, profiles, preferences and attribution. Version 1 backups remain importable. JSON transfers are limited to 32 MiB. Restores validate and apply transactionally, create a safety export and may require profile reselection. Older databases receive a pre-migration snapshot.

### Safe upgrade

1. Export and verify a JSON backup; retain an independent copy.
2. Stop the service and take a consistent independent SQLite backup. If copying database files directly, retain any associated WAL sidecar with the database; do not copy a live database casually.
3. Update the source to the intended release and rebuild using the same Compose project, volume and environment.
4. Verify health, existing records, backup access and live synchronisation before reopening external access.

```sh
docker compose up --build --detach --wait
```

Rollback requires the previous image and a compatible database snapshot. Restoring an earlier snapshot discards subsequent writes.

> **Never run `docker compose down --volumes` against a production installation unless you intend to delete its persistent data.**

## Development and testing

Native development requires Go and a CGO-compatible C compiler (for example GCC). From a POSIX shell:

```sh
CGO_ENABLED=1 DB_PATH=./checklist.db go run ./cmd
CGO_ENABLED=1 go build -o checklist ./cmd
```

PowerShell equivalent:

```powershell
$env:CGO_ENABLED = '1'
$env:DB_PATH = './checklist.db'
go run ./cmd
```

Existing Make targets include `up`, `down`, `logs`, `build` and `test`.

### Regression checks

```sh
go test -count=1 ./...
go test -race -count=1 ./...
go vet ./...
go build ./cmd
node --check static/js/live.js
node tests/phase4-browser.cjs
node tests/phase5-browser.cjs
node tests/phase6-browser.cjs
```

Browser suites require development-only Node.js, Playwright Core and local Chromium. Use isolated test databases and volumes. The Phase 5 and 6 suites support testing against a supplied origin; LAN HTTP and local HTTPS were exercised during development.

### Release validation

All six modernisation phases and final manual UAT were approved, including Android, iOS and desktop PWA installation, profile preferences, overview and detail synchronisation, offline indication, sleep/wake recovery and screen-reader accessibility.

Local Lighthouse testing recorded performance scores of 100 for the profile picker and 99 for a populated checklist, with accessibility scores of 100 on both. Local SSE samples were approximately 101–112 ms. These are development measurements, not production guarantees. The 150 KB transfer target was not met, and production tunnel latency was not separately measured.

## Troubleshooting

| Issue                                | Resolution                                                                                                                                                                                                         |
| ------------------------------------ | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| Container healthy but host URL fails | Check `docker compose ps` and `docker compose logs checklist`. The application must listen on 8080 inside the container even when `HOST_PORT` is different. Recreate the container after correcting configuration. |
| Health check fails                   | Inspect logs and request `/healthz`; a healthy response is HTTP 204.                                                                                                                                               |
| Remote URL fails                     | Verify Cloudflared is running and the tunnel origin matches the published host port.                                                                                                                               |
| PWA will not install                 | Use HTTPS or localhost and verify the manifest and icons are served successfully.                                                                                                                                  |
| Live updates delayed                 | Check the `/events` stream, proxy buffering and cache rules. Verify connectivity and reconnection.                                                                                                                 |
| Old styling remains                  | Revisit the app online to allow the versioned service worker to update, then reopen it.                                                                                                                            |
| Profile selection lost after restore | Select a restored profile again; stale selections are intentionally invalidated where applicable.                                                                                                                  |

For example, on Windows with `HOST_PORT=9876`:

```powershell
docker compose ps
docker compose logs --tail 50 checklist
curl.exe -v http://127.0.0.1:9876/healthz
```

Expected port mapping: `9876->8080/tcp`. Expected application log: listening on port `8080`.

## License

MIT.
