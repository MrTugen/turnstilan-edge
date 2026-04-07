# TurnstiLAN Edge

Backend for controlling and handling the turnstiles used at our LAN-parties.

Local edge node that sits between the API and the physical turnstiles (Rasberry Pi's). It keeps a local SQLite copy of participant data, makes real-time entry/exit decisions based on RFID scans, and uploads access events back to the API when connectivity allows.

## How it works

1. **Turnstiles connect** to the edge via WebSocket on port `7788`.
2. **API syncs** a full participant snapshot to the local database every 15 s.
3. **RFID scans** are evaluated locally (allow/deny) with no round-trip to the API.
4. **Access events** are queued in an outbox and uploaded to the API in batches.

### Decision logic

| Direction | Allow when                                        | Result     |
| --------- | ------------------------------------------------- | ---------- |
| **Entry** | RFID found, `stop = 0`, status ∈ {0, 2}           | status → 1 |
| **Exit**  | RFID found, `stop = 0`, status = 1, no night lock | status → 0 |

Night lock: participants with `accessRule = 1` are denied exit between 23:00–08:00.

## Requirements

- Node.js ≥ 22
- Turnstiles reachable on TCP `7788`
- Outbound HTTPS to a API
- API endpoints (examples): `POST /internal/edge/snapshot/full`, `POST /internal/edge/events/batch` (see `examples/`)

## Setup

```bash
npm install
cp .env.example .env   # edit with your values
npm start              # or: npm run dev
```

Key environment variables (see `.env.example` for all options):

| Variable            | Description                                  |
| ------------------- | -------------------------------------------- |
| `EDGE_SECRET`       | Shared secret for API authentication         |
| `API_BASE_URL`      | API base URL                                 |
| `DEVICE_DIRECTIONS` | JSON map of device SN → `"entry"` / `"exit"` |
| `DB_PATH`           | Path to SQLite database file                 |

## HTTP API (port 8080)

| Method | Path                                | Description                                 |
| ------ | ----------------------------------- | ------------------------------------------- |
| GET    | `/health`                           | Edge status, participant/event/device stats |
| GET    | `/participants/:id`                 | Lookup participant by checkin ID            |
| POST   | `/devices/:sn/open`                 | Manual door open                            |
| GET    | `/devices/:sn/info`                 | Device hardware info                        |
| GET    | `/devices/:sn/users`                | Paginated user list on device               |
| POST   | `/devices/:sn/sync-user/:checkinId` | Push single participant to device           |
| GET    | `/devices/:sn/user/:enrollid`       | Read stored card for user on device         |
| POST   | `/devices/:sn/reinit`               | Re-initialize device                        |
| POST   | `/sync/full`                        | Trigger manual snapshot sync                |
| POST   | `/outbox/flush`                     | Trigger manual event upload                 |

## Running as a service

```bash
cp systemd/turnstilan-edge.service /etc/systemd/system/
systemctl daemon-reload
systemctl enable --now turnstilan-edge
```

## Project structure

```
src/
  index.js            Entry point, wires everything together
  ws-server.js        WebSocket server for turnstile protocol
  decision-engine.js  Entry/exit allow/deny logic
  sync-service.js     Pulls participant snapshots from API
  outbox-service.js   Uploads access events to API
  device-sync.js      Pushes RFID data to connected turnstiles
  device-registry.js  Manages active device connections
  http-api.js         Fastify REST API for health and admin
  api-client.js       HTTP client for external API
  rfid.js             RFID normalization and format conversion
  db.js               SQLite schema and queries
  config.js           Environment configuration
  logger.js           Structured JSON logger
  time.js             Night-lock and timestamp utilities
```
