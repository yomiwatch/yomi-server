# Reachable over the internet (part 3) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Friends outside the home reach the owner's server at its one web address (`https://<id>.s.yomi.watch[:port]`) through a port the owner opens in the router, while TVs keep using the LAN, the admin screen stays LAN-only, and the exposed endpoints are hardened.

**Architecture:** Yomi Connect keeps two A records per server: `<id>.s.yomi.watch` (the public IPv4 while internet access is on, otherwise the LAN IP) and the new `lan.<id>.s.yomi.watch` (always the LAN IP). The server never names its public IP: Connect takes it from the source address of the signed address update, which the server sends over IPv4. The server's certificate also covers `*.<id>.s.yomi.watch`, so the LAN name has valid TLS. TVs learn the LAN URL from the pairing poll and from `GET /api/v1/server`, and try it before the public URL. A live check asks Connect to connect back to the public IP and port, and the server dials its own public address (NAT loopback). Both checks compare the TLS certificate they see with the server's own certificate.

**Tech Stack:** Go (yomi-server, yomi-connect, certmagic, net/http), SQLite; Solid + Vite + TypeScript + vitest (web/admin, yomi-tv).

**Spec:** `/Users/jesse/dev/yomi/yomi-server/docs/superpowers/specs/2026-11-25-users-web-friends-design.md`. It is binding in the section "Reachable over the internet (part 3)", decision 15, the anti-goals and the Constraints. Follow-ups are folded in from `docs/superpowers/plans/2026-11-26-web-part2-followups.md` (password confirmation not covered by the lockout) and `docs/superpowers/plans/2026-11-26-users-part1-followups.md` (no lockout on ChangePassword; the `__Host-yomi_user` ruling; `s.yomi.watch` not yet on the PSL).

## Global Constraints

- Ports are unchanged: the admin screen is **8097** (http, LAN), the TV API and web version are **8098** (https, the TV port, `cfg.HTTPSPort`). The router forwards *external port* (TCP) to `<LAN IP>:<HTTPSPort>`. The admin port is never forwarded, advertised or put in any URL.
- **One address (decision 15):** the canonical web address is `WebURL()`, which is `https://<id>.s.yomi.watch:<P>`. `P` is the external port while internet access is active, otherwise `HTTPSPort`, and `:443` is never written. The custom URL takes precedence when it is set. Invitations, password links, the web app and Connect's `serverURL` all use it.
- **Default external port = `HTTPSPort` (8098).** With the default, switching internet access on or off changes only where DNS points. The origin, cookies, home-screen icons and open invitation and password links all stay valid. With another port the origin changes. The admin UI then says that N open invitations and M password links must be shared again (Link opnieuw delen) and that home-screen icons must be added again. Re-issuing is acceptable per the spec.
- **LAN name:** `lan.<id>.s.yomi.watch` always points at the private IPv4 (Connect mode only). It serves only the bearer-token TV API. Web pages on it redirect (308) to `WebURL()`, and `/api/v1/web/*` on it answers `403 wrong_address`. This is how the anti-goal "two addresses in the browser" is kept.
- **Certificate:** certmagic manages `[]string{"<id>.s.yomi.watch", "*.<id>.s.yomi.watch"}`. The wildcard's DNS-01 TXT also goes on `_acme-challenge.<id>.s.yomi.watch`, so the Connect challenge routes stay unchanged. This costs one extra Let's Encrypt certificate per server, once.
- **Public IP:** Connect uses the client address of the signed `PUT /v1/servers/{id}/address` (its existing `clientIP`, which trusts `X-Forwarded-For` only from its trusted proxies). The server cannot choose it. The address must be IPv4 and public. Not public means: private, loopback, link-local, CGNAT 100.64.0.0/10, unspecified, multicast or broadcast. Anything else gives `400 no_public_ip`. The server's Connect client dials `tcp4` for this call and for the reachability check only.
- **IPv6:** part 3 publishes only A records (no AAAA). A line without its own public IPv4 (CGNAT, DS-Lite) gets the `timeout` result with an explanation that points to the owner's own address.
- **Public IP changes:** while internet access is on, the server sends the address update every `AddressInterval` (5 min) even if the LAN IP did not change. Connect only calls DNS when an IP changed. The DNS TTL stays 60 s. Connect's address limit goes from 20 to 40 per hour per server.
- **Setting:** `settings.internet_port` holds the external port as a decimal string. When it is missing or `"0"`, internet access is off. `connect.Service` owns it: it reads the setting at `begin` and writes it in `SetInternetPort`. Leaving Connect mode (to custom or unset) deletes the setting, so going back never exposes the server again without asking. The external port must be 1–65535 and must not equal `HTTPPort`.
- **Own address (custom URL):** nothing extra. The section explains this and the API answers `409 internet_unavailable` with `reason: "custom"`.
- **Older Connect:** an address update answered `204` without a body means the service has no LAN name and no public address (`LANSupported=false`). The server then works exactly as today, and internet access is `internet_unavailable` with `reason: "connect_unsupported"`. Connect is deployed before servers ship.
- **Reachability results** (server, shown in plain words in en/nl):
  - Outside: `ok`, `port_closed`, `timeout`, `other_device`, `no_public_ip`, `connect_unsupported`, `certificate_pending`.
  - Loopback: `ok`, `failed`, `other_device`, `skipped`.
- **Hardening:**
  - Per-IP limits key IPv6 by /64 (`clientKey`), also for `POST /devices/request` and `/devices/exchange`.
  - Failed exchanges have a global cap of 60 per minute.
  - Sign-in lockout stays at 10 per username per source in 15 min. It gains a cap of 50 failures per username from all sources in 15 min.
  - Wrong passwords on `confirm-password` and `PUT /web/me/password` count in the user's lockout under the source `"session"`. All sessions together get 10 in 15 min. A refused attempt also ends that session.
  - `GET` of invitation and password-link tokens: 30 per minute per IP.
  - No user enumeration: unknown and known usernames lock and answer the same way.
- **Security headers** on every TV-port response:
  - All responses: `X-Content-Type-Options: nosniff` and `Referrer-Policy: no-referrer`.
  - Over TLS only: `Strict-Transport-Security: max-age=31536000`, without includeSubDomains or preload.
  - Web-app pages also get `X-Frame-Options: DENY`, `Cross-Origin-Opener-Policy: same-origin` and `Permissions-Policy: camera=(self), microphone=(), geolocation=()`. Part 4's scanner needs the camera.
- **Host check, TV port:** the allowed hosts are:
  - IP literals, names without a dot, and `.local` names;
  - the Connect name and the LAN name;
  - the custom URL host and `AdminHosts`.

  Anything else gets `403 host_not_allowed`. The canonical-host redirect runs only in Connect mode, because behind the owner's own proxy the Host header may be rewritten.
- **Admin port is LAN-only:** the admin client address (`adminClientIP`) must be local (`localAddr`): loopback, RFC 1918, link-local, ULA fc00::/7 or CGNAT 100.64/10 (Tailscale). Anything else gets `403 admin_lan_only`.
- **Remote viewers (for part 5, only marked):** `(*API).isRemote(r) = !localAddr(tvClientIP(r))`. Nothing uses it yet.
- **PSL:** `s.yomi.watch` is not on the PSL yet. Sibling servers are same-site, and anyone can register one with Connect. The defences that do not rely on SameSite stay:
  - `__Host-` cookie;
  - JSON-only changes;
  - CORS `*` without credentials;
  - two cookies count as signed out.

  Only `__Host-yomi_user` is read.
- **Yomi Connect never learns who watches:** no new field sent to Connect carries a username, a client IP of a viewer or an email address. It sees only the server's own IP, port and certificate fingerprint.
- **Error codes** go in `internal/apierr/codes.go`, each with a doc comment. Every new code gets en/nl texts in `web/admin/src/i18n` and, after `npm run gen-codes`, in yomi-tv (its i18n test demands it). New codes: `admin_lan_only` (403), `wrong_address` (403), `internet_unavailable` (409), `invalid_internet_port` (400). `host_not_allowed` (403) is reused on the TV port, and its doc is updated.
- UI text is English with a Dutch translation. Errors are shown through `code`.

## Review Focus

1. **Host differs from the canonical one only by port.** For example `WebURL` is `https://abc.s.yomi.watch` (external 443) and the browser's request arrives on internal 8098 with Host `abc.s.yomi.watch`. It must be served, not redirected, and must never loop. Pinned: Task 6 `TestCanonicalHostIgnoresPort`.
2. **The ISP changes the public IP while internet access is on.** DNS must follow within one address interval although the LAN IP is unchanged. Pinned: Task 3 `TestPublicAddressRefreshedEveryInterval`.
3. **The owner switches to the own address (or unset) while internet access is on, and later back to Connect.** The server must not be exposed again silently. Pinned: Task 5 `TestLeavingConnectModeClearsInternet`.
4. **A TV paired before part 3 has no stored LAN URL, and internet access goes on with another external port.** The TV must still reach the server through the derived LAN name. Pinned: Task 10 `serverCandidates derives the LAN name for a yomi.watch host` and `falls back to the public URL`.
5. **A stolen "Ingelogd blijven" session guesses the password through confirm-password, from changing IPs.** The lockout counts per user and ends the session. Pinned: Task 8 `TestConfirmPasswordLockoutEndsSession`.

---

## File structure

| Repo | File | Responsibility |
|---|---|---|
| yomi-connect | `protocol/protocol.go`, `protocol/validate.go` | `AddressRequest.PublicPort`, `AddressResponse`, `PairPollResponse.LANURL`, reachability types, `CodeNoPublicIP`, `PublicIPv4` |
| yomi-connect | `internal/store/store.go` | `public_ip`/`public_port` columns + migration, `Address`, `URL`, `LANURL` |
| yomi-connect | `internal/api/api.go` | address handling (LAN name, public A record), poll lanURL, limits |
| yomi-connect | `internal/api/reach.go` (new) | `POST /v1/servers/{id}/reachability` |
| yomi-connect | `internal/pairing/pairing.go` | `Claimed{ServerURL, LANURL}` |
| yomi-connect | `client/client.go` | `PutAddress`, `CheckReachability` (IPv4-only transport) |
| yomi-server | `internal/connect/internet.go` (new) | internet port, `InternetStatus`, `LANHostname` |
| yomi-server | `internal/connect/reach.go` (new) | `CheckReachability` (Connect + loopback) |
| yomi-server | `internal/connect/connect.go`, `acme.go` | `PutAddress`, periodic public refresh, wildcard cert |
| yomi-server | `cmd/yomi-server/address.go`, `main.go` | controller forwarding, `webURL`/`lanURL` |
| yomi-server | `internal/httpapi/admin_internet.go` (new) | `GET/PUT /internet`, `POST /internet/check` |
| yomi-server | `internal/httpapi/tv_guard.go` (new) | TV-port Host check, canonical redirect, security headers |
| yomi-server | `internal/httpapi/netclass.go` (new) | `localAddr`, `isRemote`, admin LAN-only middleware |
| yomi-server | `internal/accounts/auth.go`, `internal/users/*.go`, `internal/auth/devices.go`, `internal/httpapi/web_*.go`, `tv.go` | lockouts and limits |
| yomi-server | `web/admin/src/pages/InternetSection.tsx` (new), `Settings.tsx`, `api/types.ts`, `i18n/*.json` | the "Bereikbaar via internet" section |
| yomi-tv | `src/core/api/pickBase.ts` (new), `src/core/api/types.ts`, `src/core/api/tv.ts`, `src/core/pairing/connectFlow.ts`, `src/state/app.ts`, `src/screens/Pairing.tsx` | LAN first, public as the fallback |

---

### Task 1: Connect: LAN name and public address record

**Files:**
- Modify: `/Users/jesse/dev/yomi/yomi-connect/protocol/protocol.go`, `protocol/validate.go`, `internal/store/store.go`, `internal/api/api.go`, `client/client.go`, `README.md`
- Test: `internal/api/api_test.go`, `internal/store/store_test.go`, `protocol/validate_test.go`, `client/client_test.go`

**Interfaces:**
- Produces:
  - `protocol.AddressRequest{LANIP string; Port int; CustomURL string; PublicPort int \`json:"publicPort,omitempty"\`}`
  - `protocol.AddressResponse{Hostname string \`json:"hostname"\`; LANHostname string \`json:"lanHostname,omitempty"\`; PublicIP string \`json:"publicIP,omitempty"\`}`
  - `protocol.CodeNoPublicIP = "no_public_ip"` (400)
  - `protocol.PublicIPv4(a netip.Addr) bool`
  - `store.Address{LANIP string; Port int; CustomURL, PublicIP string; PublicPort int}`
  - `(*store.Store).SetAddress(ctx, id string, a store.Address) error`
  - `store.Server` gains `PublicIP string; PublicPort int`
  - `(store.Server).URL(zone string) string`: the public form `https://<id>.<zone>[:<PublicPort>]` (no port for 443) when `PublicPort > 0`
  - `(store.Server).LANURL(zone string) string`: `https://lan.<id>.<zone>:<Port>` when LANIP is set and there is no custom URL, else ""
  - `(*client.Client).PutAddress(ctx, req protocol.AddressRequest) (protocol.AddressResponse, error)` dials `tcp4` when `req.PublicPort > 0`. An answer of 204 gives the zero response and nil.
  - `SetAddress` and `SetCustomURL` are kept, as wrappers that drop the response.

- [ ] **Step 1: Write the failing tests**

Use signed recorder requests in the style of `claimRec`, with `RemoteAddr` set to fix the source.

```go
func TestSetAddressSetsLANName(t *testing.T) // SetAddress("192.168.2.6", 8443): e.mem.A(id+"."+zone) == "192.168.2.6" && e.mem.A("lan."+id+"."+zone) == "192.168.2.6"; PutAddress response {Hostname: id+"."+zone, LANHostname: "lan."+id+"."+zone, PublicIP: ""}
func TestPublicAddressFromSource(t *testing.T) // RemoteAddr "203.0.113.7:4000", body {lanIP:"192.168.2.6",port:8098,publicPort:8098} → 200 {publicIP:"203.0.113.7"}; A(id)=="203.0.113.7"; A(lan.id)=="192.168.2.6"; GetServer: PublicIP "203.0.113.7", PublicPort 8098, URL(zone)=="https://"+id+"."+zone+":8098"; publicPort 443 → URL(zone)=="https://"+id+"."+zone
func TestPublicAddressRefusesNonPublicSource(t *testing.T) // RemoteAddr "192.168.1.1:1", "100.64.0.1:1", "[2001:db8::1]:1" → 400 no_public_ip each; A(id) unchanged
func TestPublicAddressIgnoresForgedForwardedFor(t *testing.T) // untrusted peer 203.0.113.7 with X-Forwarded-For 198.51.100.1 → publicIP "203.0.113.7"
func TestPublicOffPointsBackToLAN(t *testing.T) // after the public update, {lanIP,port} → A(id)=="192.168.2.6", stored PublicIP=="" && PublicPort==0
func TestCustomURLDeletesBothRecords(t *testing.T) // after SetAddress, SetCustomURL → A(id)=="" && A(lan.id)==""; LANURL(zone)==""
func TestAddressLimit(t *testing.T) // 40 updates in an hour OK, 41st → 429 rate_limited
func TestStoreMigratesPublicColumns(t *testing.T) // a file DB created with the old CREATE TABLE (no public_*) opens; GetServer returns PublicIP "" and PublicPort 0
func TestPublicIPv4(t *testing.T) // true: 203.0.113.7, 8.8.8.8; false: 10.0.0.1, 172.16.0.1, 192.168.1.1, 127.0.0.1, 100.64.0.1, 169.254.1.1, 0.0.0.0, 224.0.0.1, 255.255.255.255, 2001:db8::1
func TestPutAddressOldService204(t *testing.T) // httptest answering 204 → (protocol.AddressResponse{}, nil)
```

- [ ] **Step 2: Run the tests to verify they fail**

Run: `cd /Users/jesse/dev/yomi/yomi-connect && go test ./...`
Expected: FAIL (undefined `PutAddress`, `PublicIPv4`, `store.Address`).

- [ ] **Step 3: Implement**

- **Store:** add `public_ip TEXT NOT NULL DEFAULT ''` and `public_port INTEGER NOT NULL DEFAULT 0`. Use `ALTER TABLE ADD COLUMN` when `PRAGMA table_info(servers)` lacks them; this runs on every Open.
- **`handleAddress`:** validate `PublicPort` (0 or 1–65535, else `invalid_port`). `PublicPort` is not allowed together with a custom URL (`invalid_address_request`).
- **`setLANAddress`:** under the per-server lock, `SetA("lan.<id>.<zone>", lanIP)` when the LAN IP changed. Then set `SetA("<id>.<zone>", publicIP or lanIP)` when the IP that record points at changed. Store the address after DNS succeeds. Answer `200 AddressResponse`.
- **`setCustomURL`:** delete both A records.
- **Limits:** `addressPerServer = 40`.
- **README:**
  - The intro: "A records pointing to private IPv4 addresses" becomes the two records.
  - The routes table and the address status codes.
  - `no_public_ip`.
  - Limits.
  - The client package line.

- [ ] **Step 4: Run the tests to verify they pass**

Run: `go test ./...`
Expected: PASS (including the existing `TestRegisterAndSetAddress`, `TestSetAddressRejectsPublicIP`).

- [ ] **Step 5: Commit**

```bash
git add -A && git commit -m "Address: LAN name and public A record from the request's source"
```

### Task 2: Connect: LAN URL in the pairing poll and the reachability route

**Files:**
- Create: `/Users/jesse/dev/yomi/yomi-connect/internal/api/reach.go`
- Modify: `internal/pairing/pairing.go`, `internal/api/api.go`, `protocol/protocol.go`, `client/client.go`, `README.md`
- Test: `internal/api/api_test.go`, `internal/api/reach_test.go`, `internal/pairing/pairing_test.go`

**Interfaces:**
- Consumes: `store.Server.URL`, `LANURL`, `protocol.PublicIPv4` (Task 1).
- Produces:
  - `pairing.Claimed{ServerURL, LANURL string}`
  - `(*pairing.Manager).Claim(code string, to Claimed) (secretHash string, err error)`
  - `(*pairing.Manager).Poll(token string) (Claimed, error)`
  - `protocol.PairPollResponse{ServerURL string \`json:"serverURL"\`; LANURL string \`json:"lanURL,omitempty"\`}`
  - `protocol.ReachabilityRequest{Port int \`json:"port"\`}`
  - `protocol.ReachabilityResponse{IP string \`json:"ip"\`; Result string \`json:"result"\`; Fingerprint string \`json:"fingerprint,omitempty"\`}`
  - `protocol.ReachOK="ok"`, `ReachRefused="refused"`, `ReachTimeout="timeout"`, `ReachNoTLS="no_tls"`
  - Route `POST /v1/servers/{id}/reachability` (signed)
  - `api.Config.DialReach func(ctx context.Context, network, addr string) (net.Conn, error)`, default `(&net.Dialer{Timeout: 5*time.Second}).DialContext` with `"tcp4"`
  - `(*client.Client).CheckReachability(ctx, port int) (protocol.ReachabilityResponse, error)`, which dials `tcp4`

- [ ] **Step 1: Write the failing tests**

```go
func TestPollGivesLANURL(t *testing.T) // SetAddress("192.168.2.6",8443), claim, poll → {ServerURL:"https://"+id+"."+zone+":8443", LANURL:"https://lan."+id+"."+zone+":8443"}; with a custom URL → LANURL ""
func TestReachabilityOK(t *testing.T) // RemoteAddr 203.0.113.7; DialReach records (network, addr) and dials a local TLS test server; port 9443 → 200 {ip:"203.0.113.7", result:"ok", fingerprint: hex(sha256(leaf DER))}; network=="tcp4", addr=="203.0.113.7:9443"; the test server saw SNI id+"."+zone
func TestReachabilityResults(t *testing.T) // DialReach returns syscall.ECONNREFUSED → "refused"; a context deadline → "timeout"; a plain TCP listener that closes → "no_tls"; all 200 without fingerprint
func TestReachabilityRefusesNonPublicSource(t *testing.T) // RemoteAddr 192.168.1.5 → 400 no_public_ip; DialReach never called
func TestReachabilityInvalidPort(t *testing.T) // port 0 and 65536 → 400 invalid_port
func TestReachabilityLimit(t *testing.T) // 10 per hour per server, 11th → 429 rate_limited
```

- [ ] **Step 2: Run the tests to verify they fail**

Run: `go test ./internal/...`
Expected: FAIL.

- [ ] **Step 3: Implement**

- `handleClaim` passes `Claimed{srv.URL(zone), srv.LANURL(zone)}` and `handlePoll` writes both.
- `reach.go` dials `<source>:<port>` and does a TLS handshake with `ServerName "<id>.<zone>"` and `InsecureSkipVerify` (the server compares the fingerprint), within a 10 s total deadline.
- Limits: `reachPerServer = 10` per hour and `reachGlobal = 1000` per hour.
- README: the route, its status codes, its limits, and the poll's `lanURL`.

- [ ] **Step 4: Run the tests to verify they pass**

Run: `go test ./...`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add -A && git commit -m "Pairing poll gives the LAN URL; reachability check back to the server"
```

### Task 3: Server: internet port, LAN name and wildcard certificate in connect.Service

**Files:**
- Create: `/Users/jesse/dev/yomi/yomi-server/internal/connect/internet.go`
- Modify: `internal/connect/connect.go` (`updateAddress`, `run`, `begin`), `internal/connect/acme.go` (`startACMELocked`)
- Test: `internal/connect/internet_test.go`, `internal/connect/connect_test.go` (fakeConnect answers 200 `AddressResponse` with `LANHostname "lan.srv1.s.yomi.watch"`, `PublicIP: f.publicIP` when `PublicPort > 0`, and `f.noPublic` → 400 `no_public_ip`; with the new field `legacy bool` it answers 204)

**Interfaces:**
- Consumes: `client.PutAddress` (Task 1).
- Produces:
  ```go
  const internetSetting = "internet_port"
  const ErrCodeNoPublicIP = "no_public_ip" // InternetStatus.LastError
  type InternetStatus struct {
      Port         int    // stored external port; 0 = off
      Active       bool   // Connect points <id>.s.yomi.watch at the public IP
      PublicIP     string // as Connect last reported it
      LANSupported bool   // Connect gave a LAN name on the last address update
      LastError    string // Connect's code for the last failed public update; "" after a success
  }
  func (s *Service) Internet() InternetStatus
  // SetInternetPort stores the setting (0 deletes it) and updates the address at
  // Connect right away. Connect failures are tracked (Internet().LastError /
  // Status()) and retried in the background; only local errors are returned.
  func (s *Service) SetInternetPort(ctx context.Context, port int) error
  func (s *Service) LANHostname() string // "lan."+Hostname() once LANSupported, else ""
  ```

- [ ] **Step 1: Write the failing tests**

```go
func TestInternetPortSentToConnect(t *testing.T) // start, SetInternetPort(ctx, 9443) → last address == {LANIP:"192.168.1.10", Port:8443, PublicPort:9443}; Internet() == {Port:9443, Active:true, PublicIP:"203.0.113.7", LANSupported:true}; setting internet_port == "9443"
func TestInternetOffSendsLANOnly(t *testing.T) // then SetInternetPort(ctx, 0) → last address PublicPort 0; Internet().Active false, Port 0; setting row gone
func TestInternetPortSurvivesRestart(t *testing.T) // setting "9443" stored before Start → first address request has PublicPort 9443
func TestPublicAddressRefreshedEveryInterval(t *testing.T) // AddressInterval 20ms, internet on; fake publicIP set to "198.51.100.4" → waitFor Internet().PublicIP == "198.51.100.4" (the LAN IP is unchanged)
func TestNoRefreshWhileInternetOff(t *testing.T) // AddressInterval 20ms, off: after 100ms exactly one address request
func TestLegacyConnectHasNoLANName(t *testing.T) // fake legacy → LANHostname()=="" && !Internet().LANSupported && Internet().Active==false after SetInternetPort(9443)
func TestNoPublicIPTracked(t *testing.T) // fake noPublic → Internet().LastError == "no_public_ip", Active false
func TestCertificateCoversLANName(t *testing.T) // manage seam records domains == []string{"srv1.s.yomi.watch", "*.srv1.s.yomi.watch"}
func TestAddressNeverCarriesAdminPort(t *testing.T) // cfg HTTPPort 8096, HTTPSPort 8443, internet 9443: every recorded address has Port == 8443 and PublicPort ∈ {0, 9443}
```

- [ ] **Step 2: Run the tests to verify they fail**

Run: `cd /Users/jesse/dev/yomi/yomi-server && go test ./internal/connect/`
Expected: FAIL (undefined `SetInternetPort`).

- [ ] **Step 3: Implement**

- `updateAddress` builds a `protocol.AddressRequest`, and `lastAddr` becomes the request's `ip:port[+public:N]`.
- With a public port it sends on every call. `run`'s address tick already calls it.
- The response sets `publicIP`, `lanSupported` and `active` (true when `PublicIP != ""`).
- `begin` reads `internet_port`.
- `startACMELocked` manages both names.

- [ ] **Step 4: Run the tests to verify they pass**

Run: `go test ./internal/connect/`
Expected: PASS (existing `TestAddressOnlyOnChange` still passes).

- [ ] **Step 5: Commit**

```bash
git add -A && git commit -m "Connect service: internet port, LAN name and wildcard certificate"
```

### Task 4: Server: reachability and NAT-loopback check

**Files:**
- Create: `/Users/jesse/dev/yomi/yomi-server/internal/connect/reach.go`
- Test: `internal/connect/reach_test.go` (fakeConnect gains `POST /v1/servers/srv1/reachability`, answering `f.reach` or `f.reachStatus`)

**Interfaces:**
- Consumes: `client.CheckReachability` (Task 2).
- Produces:
  ```go
  type Reachability struct{ PublicIP, Outside, Loopback string }
  const (ReachOK = "ok"; ReachPortClosed = "port_closed"; ReachTimeout = "timeout"; ReachOtherDevice = "other_device"
      ReachNoPublicIP = "no_public_ip"; ReachUnsupported = "connect_unsupported"; ReachCertificatePending = "certificate_pending"
      ReachFailed = "failed"; ReachSkipped = "skipped")
  // Errors: ErrNotRegistered, ErrUnavailable (Connect not reached / 5xx), ErrTooMany (429).
  func (s *Service) CheckReachability(ctx context.Context, port int) (Reachability, error)
  // Options gains:
  Dial           func(ctx context.Context, network, addr string) (net.Conn, error) // default net.Dialer, 5 s
  OwnCertificate func(host string) []byte // leaf DER of the cached certificate for host; nil when none; default reads certCache
  ```
- How Connect's answer maps to `Outside`:
  - `ok`: `ok` when the fingerprint equals our own, otherwise `other_device`;
  - `refused`: `port_closed`; `timeout`: `timeout`; `no_tls`: `other_device`;
  - 404 `not_found`: `connect_unsupported`; 400 `no_public_ip`: `no_public_ip`;
  - no own certificate: `certificate_pending`.
- `Loopback`:
  - `skipped` when there is no public IP or no own certificate;
  - otherwise dial `tcp4` to `<PublicIP>:<port>` with SNI `Hostname()`;
  - the same fingerprint gives `ok`, another certificate `other_device`, and a dial or handshake error `failed`.

- [ ] **Step 1: Write the failing tests**

They use a local TLS listener with a self-signed certificate for `srv1.s.yomi.watch`, `OwnCertificate` returning its DER, and `Dial` mapping `"203.0.113.7:9443"` to the listener.

```go
func TestReachabilityOK(t *testing.T)               // == Reachability{"203.0.113.7", "ok", "ok"}; Dial network == "tcp4"
func TestReachabilityOtherDevice(t *testing.T)      // fingerprint of another cert → Outside "other_device"; listener serving another cert → Loopback "other_device"
func TestReachabilityClosedAndTimeout(t *testing.T) // "refused" → "port_closed"; "timeout" → "timeout"
func TestReachabilityLoopbackFails(t *testing.T)    // Dial returns an error → {Outside:"ok", Loopback:"failed"}
func TestReachabilityOldConnect(t *testing.T)       // 404 → {Outside:"connect_unsupported", Loopback:"skipped"}, err nil
func TestReachabilityNoPublicIP(t *testing.T)       // 400 no_public_ip → {Outside:"no_public_ip", Loopback:"skipped"}
func TestReachabilityCertificatePending(t *testing.T) // OwnCertificate nil → {Outside:"certificate_pending", Loopback:"skipped"}
func TestReachabilityErrors(t *testing.T)           // 429 → errors.Is(err, ErrTooMany); down → ErrUnavailable
```

- [ ] **Step 2: Run the tests to verify they fail**

Run: `go test ./internal/connect/ -run Reachability`
Expected: FAIL.

- [ ] **Step 3: Implement `CheckReachability` as specified above.**

- [ ] **Step 4: Run the tests to verify they pass**

Run: `go test ./internal/connect/`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add -A && git commit -m "Reachability and NAT-loopback check by certificate fingerprint"
```

### Task 5: Server: admin internet routes, one address and wiring

**Files:**
- Create: `/Users/jesse/dev/yomi/yomi-server/internal/httpapi/admin_internet.go`
- Modify:
  - `internal/httpapi/api.go`: the `Connect` interface, plus `Config.LANURL func() string` and `Config.HTTPSPort int`, `Config.HTTPPort int`;
  - `internal/httpapi/admin.go`: the routes;
  - `internal/httpapi/admin_manage.go`: `applyAddress` clears `internet_port` when leaving Connect mode;
  - `cmd/yomi-server/address.go`: the controller forwards the four methods (zero values or `connect.ErrNotRegistered` while nothing runs); `webURL` and the new `lanURL`;
  - `cmd/yomi-server/main.go`;
  - `internal/apierr/codes.go`;
  - `web/admin/src/i18n/{en,nl}.json` (code texts);
  - `README.md`: the admin API, error codes, and a new user section "Reachable over the internet" with the router rule.
- Test: `internal/httpapi/admin_internet_test.go`, `cmd/yomi-server/address_test.go`, `internal/httpapi/helpers_test.go` (fakeConnect gets the new methods)

**Interfaces:**
- Consumes: Tasks 3–4.
- Produces:
  ```go
  // httpapi.Connect gains:
  LANHostname() string
  Internet() connect.InternetStatus
  SetInternetPort(ctx context.Context, port int) error
  CheckReachability(ctx context.Context, port int) (connect.Reachability, error)
  // cmd/yomi-server:
  func webURL(customURL, hostname string, httpsPort int, in connect.InternetStatus) string // port = in.Port when in.Active; ":443" omitted
  func lanURL(lanHostname string, httpsPort int) string // "" when lanHostname == ""
  ```
- Routes:
  - `GET /admin/api/v1/internet` and `PUT /admin/api/v1/internet {enabled bool, port int}` → `200 internetJSON`;
  - `POST /admin/api/v1/internet/check {port int}` → `200 {publicIp, outside, loopback}`.

  ```go
  type internetJSON struct {
      Available bool `json:"available"`; Reason string `json:"reason"` // "", "custom", "unset", "connect_unsupported", "connect_not_ready"
      Enabled bool `json:"enabled"`; Port int `json:"port"`; SuggestedPort int `json:"suggestedPort"` // = HTTPSPort
      InternalPort int `json:"internalPort"`; LANIP string `json:"lanIp"`; PublicIP string `json:"publicIp"`
      Hostname string `json:"hostname"`; WebURL string `json:"webUrl"`; Active bool `json:"active"`; LastError string `json:"lastError"`
      OpenInvitations int `json:"openInvitations"`; OpenPasswordLinks int `json:"openPasswordLinks"`
  }
  ```
- Errors:
  - `PUT` outside Connect mode, or before Connect confirmed a LAN name → `409 internet_unavailable` (body also has `reason`);
  - `enabled` with a port outside 1–65535 or equal to `HTTPPort` → `400 invalid_internet_port`;
  - check `ErrTooMany` → `429 rate_limited`; `ErrUnavailable` → `502 connect_unreachable`; `ErrNotRegistered` → `409 internet_unavailable`.
- `connect_not_ready` means Connect mode while no address update has succeeded yet.
- `LANIP` is the host part of `Status().Address`.

- [ ] **Step 1: Write the failing tests**

```go
func TestInternetGetConnectMode(t *testing.T) // fake: Hostname "abc.s.yomi.watch", LANSupported, Status().Address "192.168.1.10:8098"; 1 open invitation, 1 open password link → {available:true, reason:"", enabled:false, port:0, suggestedPort:8098, internalPort:8098, lanIp:"192.168.1.10", hostname:"abc.s.yomi.watch", webUrl:"https://abc.s.yomi.watch:8098", openInvitations:1, openPasswordLinks:1}
func TestInternetPutTurnsOnAndOff(t *testing.T) // {enabled:true,port:8098} → fake SetInternetPort got 8098, 200 enabled:true; {enabled:false} → got 0
func TestInternetPutInvalidPort(t *testing.T)   // ports 0, 65536 and 8097 (HTTPPort) with enabled:true → 400 invalid_internet_port; SetInternetPort not called
func TestInternetUnavailable(t *testing.T)      // custom mode → 409 internet_unavailable reason "custom"; unset → "unset"; connect without LANSupported → "connect_unsupported"
func TestInternetCheck(t *testing.T)            // fake returns {"203.0.113.7","ok","failed"} → 200 {publicIp:"203.0.113.7",outside:"ok",loopback:"failed"}; ErrTooMany → 429 rate_limited; ErrUnavailable → 502 connect_unreachable
func TestLeavingConnectModeClearsInternet(t *testing.T) // internet_port "8098" stored, PUT /settings {addressMode:"custom",customUrl:"https://media.example"} → the setting row is gone; PUT {addressMode:"connect"} → GET /internet enabled:false
func TestWebURLUsesExternalPortOnlyWhenActive(t *testing.T) // cmd/yomi-server: webURL("", "abc.s.yomi.watch", 8098, {Port:9443}) == "https://abc.s.yomi.watch:8098"; Active:true → ":9443"; Port 443 Active → "https://abc.s.yomi.watch"; custom URL wins; lanURL("lan.abc.s.yomi.watch", 8098) == "https://lan.abc.s.yomi.watch:8098"; lanURL("", 8098) == ""
```

- [ ] **Step 2: Run the tests to verify they fail**

Run: `go test ./internal/httpapi/ ./cmd/yomi-server/`
Expected: FAIL.

- [ ] **Step 3: Implement as in the Interfaces block.** `main.go` passes `WebURL: webURL(api.CustomURL(), addr.Hostname(), cfg.HTTPSPort, addr.Internet())`, `LANURL`, `HTTPSPort` and `HTTPPort`. Then run `cd web/admin && npm test` for the code-translation test.

- [ ] **Step 4: Run the tests to verify they pass**

Run: `go test ./... && (cd web/admin && npm test)`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add -A && git commit -m "Admin API for internet access; one web address with the external port"
```

### Task 6: Server: TV-port Host check, canonical address, security headers, server URLs

**Files:**
- Create: `/Users/jesse/dev/yomi/yomi-server/internal/httpapi/tv_guard.go`
- Modify:
  - `internal/httpapi/tv.go`: `TVHandler` returns `securityHeaders(a.tvHosts(root))`, and `serverInfo` adds `url` and `lanUrl`;
  - `internal/httpapi/admin.go`: `allowedAdminHost` also accepts `LANHostname()`;
  - `internal/apierr/codes.go` (`wrong_address`; the `host_not_allowed` doc now names both ports);
  - `web/admin/src/i18n`;
  - `README.md`: the TV API `/server` fields and the headers.
- Test: `internal/httpapi/tv_guard_test.go`

**Interfaces:**
- Consumes: `Config.WebURL`, `Config.LANURL`, `Connect.LANHostname()` (Task 5).
- Produces:
  - `func (a *API) allowedTVHost(hostport string) bool`;
  - `func (a *API) tvHosts(next http.Handler) http.Handler`;
  - `func securityHeaders(next http.Handler) http.Handler`;
  - `GET /api/v1/server` adds `"url": WebURL()` and `"lanUrl": LANURL()`.
- Canonical rule:
  - It applies only when `address().mode == AddressConnect`.
  - Hostnames are compared lower case, without the port and without a trailing dot.
  - A non-canonical host with a path not under `/api/` and GET/HEAD gets 308 to `WebURL()+r.URL.RequestURI()`.
  - `/api/v1/web/` on a non-canonical host gets `403 wrong_address`.
  - The other `/api/` paths pass.

- [ ] **Step 1: Write the failing tests**

```go
func TestTVHostUnknownRefused(t *testing.T)    // Host "evil.example" GET /api/v1/web/server → 403 host_not_allowed
func TestTVHostLANNameServesTVAPI(t *testing.T) // Host "lan.abc.s.yomi.watch:8098" GET /api/v1/server with a device token → 200
func TestWebAppOnLANNameRedirects(t *testing.T) // Host lan.abc… GET "/uitnodiging/x?y=1" → 308, Location "https://abc.s.yomi.watch:8098/uitnodiging/x?y=1"
func TestWebAPIOnLANNameRefused(t *testing.T)   // Host lan.abc… POST /api/v1/web/login → 403 wrong_address
func TestCanonicalHostIgnoresPort(t *testing.T) // WebURL "https://abc.s.yomi.watch", Host "abc.s.yomi.watch:8098" GET / → 200 (not 3xx)
func TestNoRedirectInCustomMode(t *testing.T)   // custom mode, Host "192.168.1.5:8098" GET / → 200
func TestSecurityHeaders(t *testing.T)          // req.TLS set: Strict-Transport-Security == "max-age=31536000"; X-Content-Type-Options "nosniff" and Referrer-Policy "no-referrer" on GET /api/v1/web/server; GET / also has X-Frame-Options "DENY", Cross-Origin-Opener-Policy "same-origin", Permissions-Policy "camera=(self), microphone=(), geolocation=()"; without TLS no Strict-Transport-Security
func TestServerInfoGivesURLs(t *testing.T)      // GET /api/v1/server → url "https://abc.s.yomi.watch:8098", lanUrl "https://lan.abc.s.yomi.watch:8098"
func TestAdminAcceptsLANName(t *testing.T)      // admin Host "lan.abc.s.yomi.watch:8097" → not 403
```

- [ ] **Step 2: Run the tests to verify they fail**

Run: `go test ./internal/httpapi/ -run 'TVHost|WebApp|WebAPI|Canonical|NoRedirect|SecurityHeaders|ServerInfoGives|AdminAcceptsLAN'`
Expected: FAIL.

- [ ] **Step 3: Implement as in the Interfaces block.**

- [ ] **Step 4: Run all tests**

Run: `go test ./... && (cd web/admin && npm test)`
Expected: PASS (existing TV and web tests use an allowed Host; fix test helpers that send `example.com` to `abc.s.yomi.watch`).

- [ ] **Step 5: Commit**

```bash
git add -A && git commit -m "TV port: Host check, one canonical address, security headers, server URLs"
```

### Task 7: Server: admin port LAN-only and remote detection

**Files:**
- Create: `/Users/jesse/dev/yomi/yomi-server/internal/httpapi/netclass.go`
- Modify:
  - `internal/httpapi/admin.go`: `AdminHandler` wraps with `a.lanOnly` outside `checkHost`;
  - `internal/apierr/codes.go` (`admin_lan_only`);
  - `web/admin/src/i18n`;
  - `README.md` "Ports": the admin port answers only local addresses.
- Test: `internal/httpapi/netclass_test.go`

**Interfaces:**
- Produces:
  ```go
  func localAddr(ip netip.Addr) bool                    // loopback, 10/8, 172.16/12, 192.168/16, 169.254/16, 100.64/10, fc00::/7, fe80::/10; v4-in-v6 unmapped first
  func (a *API) lanOnly(next http.Handler) http.Handler // 403 admin_lan_only unless localAddr(adminClientIP(r))
  // isRemote reports a viewer outside the home (part 5: quality by upload speed). Hairpinned requests arrive with a LAN source and count as local.
  func (a *API) isRemote(r *http.Request) bool          // !localAddr(tvClientIP(r))
  ```

- [ ] **Step 1: Write the failing tests**

```go
func TestLocalAddr(t *testing.T) // true: 192.168.1.2, 10.0.0.1, 172.16.5.5, 127.0.0.1, ::1, fe80::1, fd00::1, 100.64.1.1, 169.254.1.1, ::ffff:192.168.1.2; false: 203.0.113.7, 2001:db8::1, 8.8.8.8
func TestAdminRefusesPublicClient(t *testing.T) // RemoteAddr "203.0.113.7:5000" GET /admin/api/v1/session → 403 admin_lan_only; "[2001:db8::5]:1" → 403; "192.168.1.20:5000" → 200
func TestAdminRefusesPublicClientViaTrustedProxy(t *testing.T) // TrustedProxies 10.0.0.0/8, peer 10.0.0.2, X-Forwarded-For 203.0.113.7 → 403
func TestIsRemote(t *testing.T) // peer 203.0.113.7 → true; 192.168.1.4 → false; custom mode, private peer with X-Forwarded-For 203.0.113.9 → true
```

- [ ] **Step 2: Run the tests to verify they fail**

Run: `go test ./internal/httpapi/ -run 'LocalAddr|AdminRefuses|IsRemote'`
Expected: FAIL.

- [ ] **Step 3: Implement as in the Interfaces block.**

- [ ] **Step 4: Run all tests**

Run: `go test ./... && (cd web/admin && npm test)`
Expected: PASS (admin tests already use `192.0.2.1`-style RemoteAddr? If a helper uses a non-local RemoteAddr, change it to `192.168.1.20:1234`).

- [ ] **Step 5: Commit**

```bash
git add -A && git commit -m "Admin port answers only local addresses; mark remote viewers"
```

### Task 8: Server: limits and lockouts for the exposed endpoints

**Files:**
- Modify:
  - `internal/accounts/auth.go`;
  - `internal/admins/*.go` (the call site);
  - `internal/users/users.go`, `internal/users/sessions.go` (`ConfirmPassword`), and the file with `ChangePassword`;
  - `internal/auth/devices.go`;
  - `internal/httpapi/tv.go` (`deviceRequest`, `deviceExchange`);
  - `internal/httpapi/web_auth.go`, `web_account.go`;
  - `README.md` (limits).
- Test: `internal/users/lockout_test.go`, `internal/auth/devices_test.go`, `internal/httpapi/exposure_test.go`

**Interfaces:**
- Produces:
  ```go
  // accounts
  type LockRef struct{ Lock *Lockout; Source string }
  func Authenticate(ctx context.Context, locks []LockRef, dummyHash string, now func() time.Time,
      username, password string, lookup func(ctx context.Context, name string) (int64, string, error)) (int64, error)
      // reserves in every lock first; refused if any refuses; finishes all with the same outcome
  // users
  const sessionSource = "session"     // all sessions of a user share it
  lockAllMax, lockAllWindow = 50, 15*time.Minute // s.lockAll, source "*"
  // ConfirmPassword and ChangePassword reserve (username, "session") in s.lock: ErrTooManyAttempts when refused.
  // Locked(username) also reports s.lockAll.
  // auth
  exchangeGlobalFailures = 60 // failed exchanges per minute, all IPs
  // httpapi
  func (a *API) webLimitedN(w http.ResponseWriter, r *http.Request, kind string, n int) bool // webLimited = webLimitedN(…, webLimit)
  const tokenLookupLimit = 30 // GET invitation / password-link per IP per minute (kinds "invitation-view", "password-view")
  ```
- Handler rules:
  - `deviceRequest` keys `requestLimit` by `clientKey(tvClientIP(r))`.
  - `deviceExchange` passes `clientKey(…)` to `auth.Exchange`.
  - `webConfirmPassword` and `webChangePassword` on `users.ErrTooManyAttempts`: end the session (`users.RevokeToken`), `clearUserCookie`, and answer `429 rate_limited`.

- [ ] **Step 1: Write the failing tests**

```go
// users
func TestConfirmPasswordLockout(t *testing.T)   // 10 wrong ConfirmPassword over two sessions of one user → 11th with the right password: ErrTooManyAttempts; Locked(username) true
func TestChangePasswordSharesLockout(t *testing.T) // after 10 wrong confirms, ChangePassword with the right current password → ErrTooManyAttempts
func TestSignInCapAcrossSources(t *testing.T)   // 50 failures from sources "s1".."s50" → right password from "s51": ErrTooManyAttempts; clock +15 min → success
func TestUnknownUsernameLocksLikeKnown(t *testing.T) // 10 failures each for "ghost" (no account) and "anna" from one source → the 11th of both: ErrTooManyAttempts
// auth
func TestExchangeGlobalFailureCap(t *testing.T) // 60 failed exchanges from 60 keys → 61st from a new key: ErrTooManyAttempts
// httpapi
func TestConfirmPasswordLockoutEndsSession(t *testing.T) // 10 wrong POST /web/me/confirm-password (clock +1 min after every 5, past the 5/min limiter) → 11th: 429 rate_limited and Set-Cookie clears __Host-yomi_user; GET /web/me with the old cookie → 401 user_unauthorized
func TestDeviceRequestLimitedPer64(t *testing.T) // 5 POST /devices/request from 2001:db8::1..5 → from 2001:db8::6: 429 rate_limited
func TestExchangeLimitedPer64(t *testing.T)      // 10 exchanges from 2001:db8::1..10 → from 2001:db8::11: 429
func TestTokenLookupLimited(t *testing.T)        // 30 GET /web/invitations/x from one IP → 31st: 429; same for /web/password-links/x
func TestLoginSameAnswerForUnknownUser(t *testing.T) // POST /web/login unknown user and wrong password: identical status (401), code (invalid_credentials) and message
func TestOnlyHostPrefixedCookieCounts(t *testing.T) // cookie "yomi_user=<valid session token>" (no prefix) → GET /web/me 401
```

- [ ] **Step 2: Run the tests to verify they fail**

Run: `go test ./internal/users/ ./internal/auth/ ./internal/httpapi/ -run 'Lockout|SharesLockout|CapAcross|LocksLike|GlobalFailure|Per64|TokenLookup|SameAnswer|HostPrefixed'`
Expected: FAIL.

- [ ] **Step 3: Implement as in the Interfaces block.** Admin sign-in passes `[]LockRef{{lock, source}}`, so its behaviour is unchanged.

- [ ] **Step 4: Run all tests**

Run: `go test ./...`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add -A && git commit -m "Harden exposed endpoints: per-user password-check lockout, cross-source cap, /64 pairing limits"
```

### Task 9: Admin UI: "Bereikbaar via internet"

**Files:**
- Create: `/Users/jesse/dev/yomi/yomi-server/web/admin/src/pages/InternetSection.tsx`, `InternetSection.test.tsx`
- Modify: `web/admin/src/pages/Settings.tsx` (renders `<InternetSection />` after the address section), `web/admin/src/api/types.ts`, `web/admin/src/i18n/{en,nl}.json`

**Interfaces:**
- Consumes: the routes of Task 5.
- Produces:
  - `export interface Internet` mirroring `internetJSON`;
  - `export interface InternetCheck { publicIp: string; outside: string; loopback: string }`;
  - `export default function InternetSection(): JSX.Element`.
- Content:
  - Title "Bereikbaar via internet". A switch, and an "Externe poort" number field (default `suggestedPort`).
  - The router rule "Stuur poort {port} (TCP) door naar {lanIp}:{internalPort}".
  - A **Controleren** button, and one result line each for outside and for loopback.
  - Turning it on opens a ConfirmDialog. It warns when the loopback result is not `ok` or no check ran ("In huis werkt de webversie dan niet via {hostname}; tv's blijven werken"). It lists `openInvitations`/`openPasswordLinks` to share again when the new address (`https://{hostname}` + `:{port}` unless 443) differs from `webUrl`.
  - Turning it off asks for confirmation ("Vrienden buiten je huis kunnen dan niet meer kijken").
  - With `available:false`, each `reason` gets its own explanation; for `custom`: "Je gebruikt je eigen adres; daarvoor is niets extra nodig".
- Plain-language result texts (nl; en alongside):

| result | nl |
|---|---|
| outside `ok` | Van buitenaf bereikbaar op {publicIp}:{port}. |
| `port_closed` | Je router weigert poort {port}. Controleer de doorverwijzing. |
| `timeout` | Geen antwoord op poort {port}. Controleer de doorverwijzing en firewall. Krijg je van je provider geen eigen IPv4-adres (CGNAT of DS-Lite), dan werkt dit niet; gebruik dan je eigen adres. |
| `other_device` | Op poort {port} antwoordt een ander apparaat. Stuur de poort door naar {lanIp}:{internalPort}. |
| `no_public_ip` | Yomi Connect ziet geen openbaar IPv4-adres voor je server. |
| `connect_unsupported` | Yomi Connect ondersteunt dit nog niet. |
| `certificate_pending` | Het certificaat wordt nog aangevraagd; probeer het over een paar minuten opnieuw. |
| loopback `ok` | In huis werkt hetzelfde adres ook (NAT-loopback). |
| loopback `failed` | Je router stuurt verkeer naar je eigen openbare adres niet terug naar binnen (NAT-loopback). Zet NAT-loopback/hairpin aan in je router, of gebruik je eigen adres. Tv's blijven werken. |
| loopback `other_device` | Binnen je huis antwoordt een ander apparaat op dit adres. |
| loopback `skipped` | (no line) |

- [ ] **Step 1: Write the failing tests**

```ts
it("shows the forwarding rule with the LAN IP and the internal port") // GET /internet {lanIp:"192.168.1.10", internalPort:8098, suggestedPort:8098} → text "8098 (TCP)" and "192.168.1.10:8098"
it("checks reachability and shows plain results") // click Controleren → POST /internet/check body {port:8098}; reply {outside:"timeout",loopback:"skipped"} → the timeout text is shown, no loopback line
it("warns before turning on when NAT loopback failed") // check {outside:"ok",loopback:"failed"}, switch on → dialog contains the loopback warning; confirm → PUT /internet {enabled:true,port:8098}
it("lists open links to share again when the port changes the address") // webUrl ":8098", port 443, openInvitations 2 → dialog mentions 2 invitations
it("explains that the own address needs nothing extra") // {available:false, reason:"custom"} → explanation shown, switch absent
it("turns internet access off after confirmation") // enabled:true → switch off, confirm → PUT /internet {enabled:false}
it("shows internet_unavailable and rate_limited errors via their code") // PUT 409 → translated text
```

- [ ] **Step 2: Run the tests to verify they fail**

Run: `cd /Users/jesse/dev/yomi/yomi-server/web/admin && npx vitest run src/pages/InternetSection.test.tsx`
Expected: FAIL.

- [ ] **Step 3: Implement as in the Interfaces block**, reusing `Switch`, `Field`, `Button`, `ConfirmDialog` and `ErrorText`.

- [ ] **Step 4: Run all tests**

Run: `npm test && npm run typecheck`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add -A && git commit -m "Admin: Bereikbaar via internet section with live check"
```

### Task 10: TV app: LAN first, public address as the fallback

**Files:**
- Create: `/Users/jesse/dev/yomi/yomi-tv/src/core/api/pickBase.ts`, `pickBase.test.ts`
- Modify:
  - `src/core/api/types.ts`: `ServerInfo` gains `url?: string; lanUrl?: string`, and `PairPoll` gains `lanURL?: string`;
  - `src/core/api/tv.ts`: `server(timeoutMs?: number)`;
  - `src/core/pairing/connectFlow.ts`;
  - `src/state/app.ts`;
  - `src/screens/Pairing.tsx`;
  - the i18n catalogs after `npm run gen-codes` (yomi-server checked out next to it).
- Test: `src/state/app.test.ts`, `src/core/pairing/connectFlow.test.ts`

**Interfaces:**
- Consumes: `GET /api/v1/server` `url`/`lanUrl` (Task 6) and the poll's `lanURL` (Task 2).
- Produces:
  ```ts
  export const LAN_TIMEOUT_MS = 3000;
  /** [lanUrl, serverUrl] deduped. Without lanUrl, a host <id>.s.yomi.watch with an explicit port derives https://lan.<id>.s.yomi.watch:<port>. */
  export function serverCandidates(serverUrl: string, lanUrl?: string | null): string[];
  /** Tries candidates in order (all but the last with LAN_TIMEOUT_MS, the last with 15000); only a NetworkError moves on, anything else rejects at once; all failing rejects with the last NetworkError. */
  export function pickBase<T>(candidates: string[], probe: (base: string, timeoutMs: number) => Promise<T>): Promise<{ base: string; value: T }>;
  ```
- `connectFlow`'s `paired` state becomes `{ kind: "paired"; serverUrl: string; lanUrl?: string; deviceToken: string }`.
- `AppState.savePairing(baseUrl: string, deviceToken: string, lanUrl?: string)` stores `yomi.lanUrl`.
- `start()` uses `pickBase(serverCandidates(url, lanUrl), (b, ms) => makeApi(b).server(ms))` and makes the session's API on the base that answered. When the server reports a non-empty `url` or `lanUrl` that differs from the stored one, it stores it. An empty `lanUrl` removes it.

- [ ] **Step 1: Write the failing tests**

```ts
// pickBase.test.ts
it("uses the first base that answers")              // probe ok on LAN → {base: LAN}; timeouts seen [3000]
it("moves on only after a network error")           // first rejects ApiError 401 → pickBase rejects with it; second never probed
it("throws the last network error when none answer") // both NetworkError → rejects NetworkError; timeouts seen [3000, 15000]
it("puts the stored LAN URL first")                 // serverCandidates("https://abc.s.yomi.watch:8098", "https://lan.abc.s.yomi.watch:8098") → [lan, public]
it("derives the LAN name for a yomi.watch host")     // serverCandidates("https://abc.s.yomi.watch:8098") → ["https://lan.abc.s.yomi.watch:8098", "https://abc.s.yomi.watch:8098"]
it("leaves custom URLs and port-less URLs alone")    // "https://media.example" → ["https://media.example"]; "https://abc.s.yomi.watch" → ["https://abc.s.yomi.watch"]
// app.test.ts
it("starts on the LAN URL when it answers")         // stored lanUrl answers → api() base is the LAN URL; profiles shown
it("falls back to the public URL")                  // LAN NetworkError, public ok → home/profiles via the public base
it("stores the url and lanUrl the server reports")  // server() {url:"https://abc.s.yomi.watch:9443", lanUrl:"https://lan.abc.s.yomi.watch:8098"} → storage yomi.serverUrl / yomi.lanUrl updated
// connectFlow.test.ts
it("exchanges on the lanURL first")                 // poll {serverURL, lanURL} → exchange called on lanURL; paired {serverUrl: serverURL, lanUrl: lanURL}
it("falls back to serverURL when the LAN URL fails") // LAN exchange NetworkError → exchange on serverURL → paired
```

- [ ] **Step 2: Run the tests to verify they fail**

Run: `cd /Users/jesse/dev/yomi/yomi-tv && npx vitest run src/core/api/pickBase.test.ts src/state/app.test.ts src/core/pairing/connectFlow.test.ts`
Expected: FAIL.

- [ ] **Step 3: Implement as in the Interfaces block.** `routerBlocked` still follows when all bases fail.

- [ ] **Step 4: Run all tests and the codes**

Run: `npm run gen-codes && npm test && npm run typecheck && npm run build`
Expected: PASS. The bundle size changes by less than 1 KB gzip (anti-goal: the TV gets no slower).

- [ ] **Step 5: Commit**

```bash
git add -A && git commit -m "TV: try the LAN address first, fall back to the public address"
```

### Task 11: Owner's real-router checklist

These cannot be automated: a real router, a real ISP line, real phones and DNS. The owner runs them after Tasks 1–10 are deployed (Connect first, then the server and the TV app). Each item says what passing looks like.

- [ ] **Step 0: Compatibility, after deploying Connect and before the server**
  - The unchanged server still logs "address at Yomi Connect updated" on its next address update.
  - A TV still pairs through Connect.
  - After the server's next address update, `dig +short lan.<id>.s.yomi.watch` gives the LAN IP (the back-fill).
- [ ] **Step 1: Before turning it on**
  - Yomi Connect is deployed with Tasks 1–2. The server's Settings show the internet section as available (not `connect_unsupported`).
  - The certificate for `*.<id>.s.yomi.watch` has been issued. Nothing like `certificate_failed` appears in Events.
  - Certificates: on the server deploy every existing server makes one new Let's Encrypt order for the wildcard. Until the PSL entry lands these count against the shared `yomi.watch` limits, so with many servers watch the count of issued orders (and the Events of a few servers) against Let's Encrypt's rate limits.
  - DNS-rebind protection: from a device on the home network, **using the router's DNS** (not a public resolver), `dig lan.<id>.s.yomi.watch` gives the LAN IP. Fritz!Box, dnsmasq, Pi-hole and AdGuard often drop public names that resolve to private IPs; an exception made for `<id>.s.yomi.watch` alone does not cover `lan.<id>.s.yomi.watch`, so add it (or the whole `s.yomi.watch`). Otherwise TVs silently depend on NAT loopback.
  - VPN egress: if the server's traffic goes out through a VPN (gluetun, or a VPN on the whole NAS), Connect sees and publishes the VPN's exit IP, not the home's. Step 2's check then gives `timeout`; route the server's traffic outside the VPN or do not use internet access.
  - A paired TV started once. `yomi.lanUrl` is stored, which is visible as playback still working after the steps below.
- [ ] **Step 2: Router**
  - Forward TCP 8098 to `<LAN IP>:8098`.
  - Controleren gives outside `ok`, and loopback `ok` or `failed` with the explanation.
  - Turn NAT loopback off or on in the router if it can, and check that the loopback result follows.
- [ ] **Step 3: Turn it on (port 8098)**
  - Within 5 minutes, `dig +short <id>.s.yomi.watch` gives the public IP and `dig +short lan.<id>.s.yomi.watch` gives the LAN IP.
  - An invitation link made before switching on still opens, at home and on a phone on 4G/5G.
- [ ] **Step 4: Outside the home (phone on mobile data, Wi-Fi off)**
  - Accept an invitation, sign in, choose a profile with the PIN, and play an episode and a film (transcoded).
  - Add to home screen and reopen from the icon.
  - The manual checks from part 2 run on this phone too: fullscreen, orientation lock, iPhone ManagedMediaSource, next episode, the production CSP, status bar and safe area.
- [ ] **Step 5: Inside the home**
  - The web version works at the same address on a laptop. This depends on NAT loopback; when it fails, the warning was shown.
  - The TV starts and plays quickly. A router log or the Events `remote` marker is not needed; the test is that it keeps working with NAT loopback off.
- [ ] **Step 6: The admin screen is not exposed**
  - From the phone on mobile data, `http://<public IP>:8097` does not answer (not forwarded).
  - Even if it were forwarded for a moment as a test, every request gets `admin_lan_only`.
  - If the server has a global IPv6 address, `http://[<server IPv6>]:8097/admin/` from outside gives `admin_lan_only` or no answer.
  - Reverse proxy: if the owner runs one (NPM, SWAG, Caddy), check from the phone on 4G that no proxy host reaches port 8097. A proxy host that does gets `admin_lan_only` (forwarded requests from a proxy not in `YOMI_TRUSTED_PROXIES` are refused), but it should not exist at all.
- [ ] **Step 7: Another external port (e.g. 443 → 8098)**
  - The dialog lists the open links to share again.
  - The new address works from outside.
  - A TV paired before part 3 (no `lanUrl`) still starts, through the derived LAN name.
- [ ] **Step 8: Public IP change**
  - Restart the modem (or wait for a new lease). Within about 6 minutes the name points at the new IP and the phone on 4G reconnects.
- [ ] **Step 9: Turn it off**
  - The dialog tells you to remove the port forwarding rule. Before removing it: from the phone on 4G, `https://<public IP>:<port>/api/v1/server` gives `403 internet_off` (the server refuses public clients).
  - Remove the forwarding rule in the router. From the phone on 4G, `https://<public IP>:<port>` no longer answers at all.
  - DNS goes back to the LAN IP. The phone on 4G no longer connects. TVs and the web version at home keep working.
  - Turn it on again and switch the address to *not set up* (or an own address): `dig +short <id>.s.yomi.watch` gives the LAN IP again within a minute. Remove the router rule.
- [ ] **Step 10: Hardening spot checks (phone on 4G)**
  - The 6th wrong sign-in within a minute gives "too many attempts".
  - The response headers of `/` show HSTS, `X-Frame-Options: DENY` and `Referrer-Policy: no-referrer`.
  - From a laptop at home: `https://lan.<id>.s.yomi.watch:8098/` redirects to the web address, and `https://lan.<id>.s.yomi.watch:8098/api/v1/web/server` gives `wrong_address`.
- [ ] **Step 11: PSL and abuse (priority, before launch)**
  - Check the status of the `s.yomi.watch` Public Suffix List request (yomi-connect README). Open it if it is not done: the owner files it (set `PSL_TXT`, re-run `setup-vps.sh`, open the pull request).
  - The owner creates the mailbox **abuse@yomi.watch** and watches it; Connect's README and its `server_blocked` error name it as the abuse contact.
  - On the VPS, try the kill switch on a test server: `yomi-connect block <id> test` (see Connect's README, Operations) removes `<id>` and `lan.<id>` (`dig` answers NXDOMAIN) and the server's Settings show "blocked by Yomi Connect"; `yomi-connect unblock <id>` brings both names back at the LAN IP.
  - With internet access on, Settings only says "Reachable at ..." once Connect verified the server on the public port; with the forwarding rule removed it says why it is not reachable from the internet, and `dig +short <id>.s.yomi.watch` gives the LAN IP.

---

## Self-review

- **Spec coverage:**
  - The one public address: Tasks 1, 3, 5, 6.
  - LAN-first TV: Tasks 1–2 (LAN name, poll), 6 (`lanUrl`), 10.
  - Certificate coverage: Task 3.
  - Links made before the switch: Global Constraints (default port) and Task 9 (re-share dialog).
  - Public IP learning and IPv6: Tasks 1, 3 and Global Constraints.
  - Port and NAT-loopback check with plain words: Tasks 2, 4, 9.
  - Own address needs nothing: Tasks 5 and 9.
  - Hardening (limits, lockout incl. the part-2 follow-up and the part-1 ChangePassword item, no enumeration, Host check, security headers): Tasks 6 and 8.
  - Admin LAN-only and never advertised: Tasks 3 (`TestAddressNeverCarriesAdminPort`), 5 (port ≠ HTTPPort) and 7.
  - Remote marker for part 5: Task 7.
  - `__Host-` and PSL: Task 8 (`TestOnlyHostPrefixedCookieCounts`) and Task 11.
  - Manual testing: Task 11.
- **Type consistency:**
  - `InternetStatus`, `Reachability` and the `Reach*` constants are defined in Tasks 3–4 and used in Task 5.
  - `PutAddress`/`CheckReachability` are defined in Tasks 1–2 and used in Tasks 3–4.
  - `serverCandidates`/`pickBase` are defined and used in Task 10.
  - The `lanUrl` (JSON, server) vs `lanURL` (Connect protocol, as `serverURL`) casing is deliberate: each follows its API's existing style.
- **Review Focus:** each of the five items has its named test in Tasks 3, 5, 6, 8 and 10.
- **Proportion:** the plan holds signatures, test names and assertions. Its only code blocks are type and interface declarations. It is longer than the spec's part-3 section because it spans three repos. The design choices the spec leaves to the builder are settled once in Global Constraints and not repeated.
