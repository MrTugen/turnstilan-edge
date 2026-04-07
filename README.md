# TurnstiLAN Edge MVP

Lokal edge-node for ICv3 + to turnstiles.

Denne MVP-en gjør fire ting:

1. Kjører WebSocket-server på port `7788` mot turnstilene.
2. Holder en lokal kopi av deltakere fra ICv3 i SQLite.
3. Tar lokal beslutning for inn/ut basert på `rfid`, `status`, `stop` og nattesperre.
4. Laster opp adgangshendelser tilbake til ICv3 når linja er oppe.

## Arkitektur i denne koden

- `src/ws-server.js` mottar `reg`, `sendlog` og svarer turnstilene.
- `src/decision-engine.js` bestemmer allow/deny lokalt.
- `src/sync-service.js` henter fullt snapshot fra ICv3.
- `src/outbox-service.js` sender hendelser tilbake til ICv3.
- `src/device-sync.js` pusher RFID-brukere ned til turnstilene med `setuserinfo` og `enableuser`.
- `src/http-api.js` gir lokal health/status og manuell `opendoor`.

## Forutsetninger

- Debian 13 LXC i Proxmox
- Node.js 22+
- Utgående HTTPS fra Edge til ICv3
- Innkommende TCP 7788 fra turnstilene til Edge
- Innkommende TCP 8080 fra crew/admin til Edge om du vil bruke status/API lokalt

## Foreslått plassering

```bash
/opt/turnstilan-edge
```

## 1. Lag LXC i Proxmox

Min anbefaling:

- Debian 13
- 1 vCPU holder for MVP
- 1-2 GB RAM er plenty
- 8-16 GB disk
- statisk IP i server-VLAN
- riktig tidssone: `Europe/Oslo`

## 2. Installer Node.js

Eksempel:

```bash
apt update
apt install -y curl ca-certificates gnupg
curl -fsSL https://deb.nodesource.com/setup_22.x | bash -
apt install -y nodejs
node -v
npm -v
```

## 3. Kopier prosjektet inn i containeren

```bash
mkdir -p /opt/turnstilan-edge
cd /opt/turnstilan-edge
# kopier inn filene her
```

## 4. Installer dependencies

```bash
cd /opt/turnstilan-edge
npm install
```

## 5. Lag `.env`

Ta utgangspunkt i `.env.example`:

```bash
cp .env.example .env
nano .env
```

Det viktigste du må sette:

- `EDGE_SECRET`
- `ICV3_BASE_URL`
- `DEVICE_DIRECTIONS`
- `DB_PATH`

Eksempel:

```env
NODE_ENV=production
HTTP_HOST=0.0.0.0
HTTP_PORT=8080
WS_HOST=0.0.0.0
WS_PORT=7788
DB_PATH=/opt/turnstilan-edge/data/edge.sqlite
TZ=Europe/Oslo

EDGE_ID=turnstilan-edge-01
EDGE_SECRET=superhemmelig
ICV3_BASE_URL=https://icv3.example.no
SYNC_INTERVAL_MS=15000
OUTBOX_INTERVAL_MS=5000

DEVICE_DIRECTIONS={"ZX0006827500":"entry","ZX0006827501":"exit"}
USE_OPENDOOR_AFTER_ALLOW=false
```

## 6. Test manuelt først

```bash
cd /opt/turnstilan-edge
npm start
```

Sjekk health:

```bash
curl http://127.0.0.1:8080/health
```

## 7. Installer som systemd-service

```bash
cp systemd/turnstilan-edge.service /etc/systemd/system/
systemctl daemon-reload
systemctl enable --now turnstilan-edge
systemctl status turnstilan-edge
journalctl -u turnstilan-edge -f
```

## 8. Pek turnstilene til Edge-IP

Sett turnstilene til å koble til Edge-IP på port `7788`.

## 9. Åpne kun nødvendige porter

Eksempel med ufw eller firewall på gateway-nivå:

- turnstiles -> edge: TCP 7788
- crew/admin -> edge: TCP 8080
- edge -> ICv3: TCP 443

## 10. Monter ICv3-rutene

Se `examples/icv3-routes.js` og `examples/icv3-schema.sql`.

Du trenger minst disse endepunktene i ICv3:

- `GET /internal/edge/snapshot/full`
- `POST /internal/edge/events/batch`

## Hvordan beslutningene tas lokalt

### ENTRY
Allow hvis:

- RFID finnes i lokal snapshot
- `stop = 0`
- `status IN (0, 2)`

Ved allow:

- lokal status settes til `1`
- event havner i outbox

### EXIT
Allow hvis:

- RFID finnes
- `stop = 0`
- `status = 1`
- ikke nattesperre (`accessRule = 1` mellom 23:00 og 08:00)

Ved allow:

- lokal status settes til `0`
- event havner i outbox

## Hvordan ICv3 skal bruke eventene

ICv3 skal ikke blindt overskrive Edge under eventet. I denne MVP-en er tanken:

- ICv3 er master for deltakerdata og regler
- Edge er operativ master for passeringer on-site
- ICv3 oppdaterer `checkins.status` ut fra events som Edge sender opp

## Første tester du bør gjøre fysisk

1. Sjekk at turnstilen kobler opp og sender `reg`.
2. Sjekk at Edge svarer og at device vises i `/health`.
3. Kjør snapshot fra ICv3.
4. Sjekk at `setuserinfo` faktisk legger kort på device.
5. Scan et kjent bånd.
6. Se om `sendlog` kommer inn og om `access:1/0` alene åpner/sperrer.
7. Hvis ikke, sett `USE_OPENDOOR_AFTER_ALLOW=true` og test igjen.

## Viktig begrensning i denne MVP-en

PDF-en er ikke helt konsistent. Derfor er dette med vilje en konservativ implementasjon:

- full snapshot, ikke delta-sync
- lokal beslutning i Edge, ikke i `setuserlock`
- enkel device-sync
- ingen avansert conflict resolution utover idempotente events i ICv3

Det er nok til å få dere opp og teste reelt.
