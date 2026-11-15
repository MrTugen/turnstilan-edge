# turnstile-edge

Edge daemon for controlling turnstiles at LAN parties. Sits between the central API and the physical ACCR turnstile devices, keeping a local SQLite cache of participants for real-time entry/exit decisions without round-tripping to the API.

## How it works

1. **Turnstiles connect** via WebSocket on port `7788`
2. **Participant snapshots** are pulled from the API every 15s and cached locally
3. **RFID scans** are evaluated instantly against the local cache
4. **Access events** are queued and uploaded to the API in batches every 5s

## Requirements

- Go 1.22+ (build only — the binary is statically linked)
- Turnstiles reachable on TCP `7788`
- Outbound HTTPS to the central API

## Build

```bash
make build            # local binary → bin/turnstile-edge
make build-pi         # cross-compile linux/arm64 → bin/turnstile-edge-linux-arm64
make test             # run all tests
```

## Setup

```bash
cp .env.example .env  # edit with your values
./bin/turnstile-edge
```

Key environment variables (see `.env.example` for all options):

| Variable            | Description                                  |
| ------------------- | -------------------------------------------- |
| `EDGE_SECRET`       | Shared secret for API authentication         |
| `API_BASE_URL`      | Central API base URL                         |
| `DEVICE_DIRECTIONS` | JSON map of device SN → `"entry"` / `"exit"` |
| `RFID_FORMAT`       | `wiegand26`, `wiegand34` (default), or `hex` |

## HTTP API (port 8080)

Open `http://<edge-host>:8080/` for the live passage display. The page is embedded
in the edge binary, uses no frontend build or external libraries, and refreshes
once per second. It shows the latest allowed scan prominently and the ten most
recent allowed scans (including the latest) with names, photos, direction, gate
and timestamps in `Europe/Oslo`. History is read from SQLite and survives restarts
and event uploads. Connection failures keep the last view visible and retry
automatically; missing photos fall back to initials.

The existing agent protocol reports granted scans, not positive sensor
confirmations. Passage cancellations and their nearest preceding allowed entry
for the same participant and gate are hidden from this display. The access
decision and event-upload contracts are unchanged.

Participant snapshots must include the nullable `image` filename from ICv4's
existing `checkins.image` column. Images load from the API origin's
`/api/img/tmp/` directory; set `PARTICIPANT_IMAGE_BASE_URL` if images are hosted
elsewhere. The browser needs access to that image host; without it, the local
history still works with initials. Edge upgrades existing SQLite caches
automatically by adding the nullable image column and history indexes.

The display and its read-only API use the existing HTTP server's network trust
boundary: there is no application login. Keep this port on the trusted gate
network, as with the existing admin/agent endpoints.

| Method | Path                                | Description                    |
| ------ | ----------------------------------- | ------------------------------ |
| GET    | `/`                                 | Live passage display           |
| GET    | `/api/passages`                      | Ten most recent allowed scans  |
| GET    | `/health`                           | Status and stats               |
| GET    | `/participants/:id`                 | Lookup participant             |
| POST   | `/devices/:sn/open`                 | Manual door open               |
| GET    | `/devices/:sn/info`                 | Device hardware info           |
| GET    | `/devices/:sn/users`                | User list stored on device     |
| POST   | `/devices/:sn/sync-user/:checkinId` | Push single participant        |
| GET    | `/devices/:sn/user/:enrollid`       | Read stored card on device     |
| POST   | `/devices/:sn/reinit`               | Re-initialize device           |
| POST   | `/sync/full`                        | Trigger snapshot sync          |
| POST   | `/outbox/flush`                     | Trigger event upload           |

## Systemd

```bash
cp systemd/turnstile-edge.service /etc/systemd/system/
systemctl daemon-reload
systemctl enable --now turnstile-edge
```

The unit file pins `TZ=Europe/Oslo` for correct night-lock evaluation (23:00–07:00).

## Project structure

```
cmd/turnstile-edge/    Entry point
internal/
  config/              Environment and .env parsing
  logger/              Structured JSON logger (stdout/stderr split)
  edgetime/            Timestamp formats and night-lock check
  rfid/                RFID normalization and Wiegand conversion
  db/                  SQLite schema and queries
  decision/            Entry/exit state machine
  apiclient/           HTTP client for central API
  syncsvc/             Periodic snapshot sync
  outbox/              Event upload with retry
  devicesync/          Push participants to ACCR devices
  registry/            Per-device WebSocket command queue
  wsserver/            ACCR WebSocket protocol handler
  httpapi/             Admin REST API
```
