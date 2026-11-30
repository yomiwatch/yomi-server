# VPS Hosting Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Yomi Server runs on a VPS or a root seedbox (swizzin included): it detects that, registers with Yomi Connect under a public-only address, opens to the internet over https, and lets the owner do the first start through a one-time setup link from the log.

**Architecture:**
- **yomi-connect** accepts a public-only address (no LAN IP). It verifies it with the existing reachability check before the `<id>` A record points at it, and its janitor, parking and re-check code learn that the LAN IP can be empty.
- **yomi-server**:
  - resolves a hosting mode (`home` or `vps`) at start from `YOMI_HOSTING` and interface detection;
  - in VPS mode, forces address mode `connect`, the internet port and admin-from-outside;
  - narrows "local" to loopback;
  - gates the first start behind an in-memory setup token.

**Tech Stack:** Go (both repos), React/TypeScript admin UI (`web/admin`, Vitest), Markdown README.

**Spec:** `docs/superpowers/specs/2026-11-30-vps-hosting-design.md`

## Global Constraints

- Both repos: commit directly on `main`. yomi-server uses yomi-connect through `replace => ../yomi-connect`, so no version bump is needed.
- Order of deployment: Connect first, then a server release. A new server against an old Connect must show "Yomi Connect does not support VPS hosting yet" (code `vps_unsupported`), never a generic failure.
- `YOMI_HOSTING` values: `auto` (default), `home`, `public`. Anything else stops the server: `YOMI_HOSTING must be auto, home or public (got %q)`. `public` together with `YOMI_ADVERTISE_IP` stops the server: `YOMI_ADVERTISE_IP cannot be combined with YOMI_HOSTING=public`.
- Detection looks only at the interface with the default route.
- In VPS mode, "local" is loopback only. The X-Forwarded-For fail-closed rule (`adminLocal`) stays.
- Plain http from outside stays `403 https_required`, also in VPS mode.
- The setup token is 32 random bytes, base64url without padding. It lives in memory only, is new at every start, and exists only in VPS mode while no administrator exists. It is compared in constant time. It goes in the header `X-Yomi-Setup` or the cookie `yomi_setup` (Path=/admin, HttpOnly, Secure, SameSite=Strict).
- Before setup, the token opens only: static files under `/admin/` that are not under `/admin/api/`, `GET /admin/api/v1/session`, `GET /admin/api/v1/setup`, `POST /admin/api/v1/setup` and `GET /admin/api/v1/rating-systems`.
- Every new API error code gets `errors.<code>` in `web/admin/src/i18n/en.json` and `nl.json` (enforced by `i18n.test.ts`) and a line in the README error-code table.
- Home mode must behave exactly as before. Every existing test stays green unchanged.

## Review Focus

1. **A home server misdetected as VPS.** A LAN machine with a private address on the default-route interface plus `docker0` must stay home mode. Covered in Task S2's table.
2. **Token leaks or replays.** A wrong token, a token after setup, and a token at an admin API path outside the allow-list must all get `403 admin_lan_only`. A wrong token costs a `setupLimit` hit. Covered in Task S5.
3. **Locked out after setup on a VPS.** The owner signs in from outside after setup and must reach the full admin API, because admin-from-outside is forced on. Covered in Task S4.
4. **Connect re-check failure with an empty LAN IP.** It must delete the `<id>` A record, not set it to an empty IP. Covered in Task C2.
5. **A public-only server swept by the 7-day janitor.** A server with a verified public-only address must never count as stale. Covered in Task C2.

---

## yomi-connect (`/Users/jesse/dev/yomi/yomi-connect`)

### Task C1: Public-only address in `PUT address`

**Files:**
- Modify: `internal/api/api.go:372-419` (`handleAddress`) and `:458-498` (`setLANAddress`)
- Test: `internal/api/api_test.go`, `internal/api/verify_test.go`

**Interfaces:**
- Produces, over the wire:
  - `AddressRequest{Port: p, PublicPort: p}` with an empty `lanIP` is accepted.
  - The response is `AddressResponse{Hostname, LANHostname: "", PublicCheck, PublicIP (once verified)}`.
  - The server side (Task S3) relies on `LANHostname == ""` for this shape.

- [ ] **Step 1: Write the failing tests** in `api_test.go`, using `e.addressRec(priv, id, "203.0.113.7:4000", "", body)` with `body = {"port":8098,"publicPort":8098}`:
  - `TestPublicOnlyAddressAccepted`: 200. `addressResponse(...).LANHostname == ""`. `e.mem.A("lan."+host)` is absent.
  - `TestPublicOnlyRequiresMatchingPorts`: `{"port":8098,"publicPort":9000}` gives 400 `invalid_address_request`. `{"port":8098}` without publicPort gives 400 `invalid_address_request`.
  - `TestPublicOnlyRefusesPrivateSource`: remote `192.168.1.5:4000` gives 400 `no_public_ip`.
  - `TestLANToPublicOnlyRemovesLANName`: set `publicBody` first (the LAN record exists), then public-only. `lan.<id>` is gone and the stored `LANIP == ""`.
  - In `verify_test.go`:
    - `TestPublicOnlyVerifiedBeforePublishing`: with a reachable `fakeYomi`, `e.mem.A(host) == "203.0.113.7"`.
    - `TestPublicOnlyUnverifiedHasNoRecord`: with an unreachable one, `e.mem.A(host)` is absent and the response has `PublicCheck != "ok"`.
- [ ] **Step 2: Run** `go test ./internal/api/ -run 'PublicOnly|LANToPublicOnly'`. Expected: FAIL (`invalid_address_request` on the accepted cases).
- [ ] **Step 3: Implement.**
  - In `handleAddress`, add `case req.LANIP == "" && req.CustomURL == "" && req.PublicPort > 0:` before `default`:
    - require `req.Port == req.PublicPort` and a valid port, else `CodeInvalidAddressRequest`;
    - `ip := s.clientIP(r)` must be `protocol.PublicIPv4`, else `CodeNoPublicIP`;
    - call `s.setLANAddress(w, r, srv.ID, store.Address{Port: req.Port, PublicIP: ip.String(), PublicPort: req.PublicPort})`.
  - In `setLANAddress`, when `a.LANIP == ""`:
    - skip the `lan.` SetA;
    - instead call `s.dns.DeleteA(ctx, s.lanHostname(id))` when `cur.LANRecordSet`;
    - leave `a.LANRecordSet` false;
    - when `addressRecordIP(a) == ""`, call `DeleteA(hostname)` instead of `SetA`;
    - set `res.LANHostname` only when `a.LANIP != ""`.
- [ ] **Step 4: Run** `go test ./...`. Expected: PASS, including every existing test.
- [ ] **Step 5: Commit** with the message "Public-only address for servers without a LAN (VPS)".

### Task C2: Code that assumed a LAN IP

**Files:**
- Modify:
  - `internal/api/verify.go` (re-check fallback, ~`:250`)
  - `internal/api/janitor.go:204` and `:136`
  - `internal/store/store.go:486`, `:494`, `:520`, `:531` (SQL)
  - `internal/api/block.go:46-48`
- Test: `internal/api/verify_test.go`, `internal/api/api_test.go` (janitor and parking tests: put them next to the existing `CleanupStale` and parking tests)

- [ ] **Step 1: Write the failing tests:**
  - `TestPublicOnlyReverifyFailureDeletesRecord`: a verified public-only server whose re-check fails ends up with `e.mem.A(host)` absent, not `""`.
  - `TestPublicOnlyNotStale`: a public-only server older than 7 days survives `CleanupStale`.
  - `TestPublicOnlyParkAndUnpark`: an inactive public-only server is parked, with its record removed. After `unpark`, the record points at the public IP again (verified) or stays absent (not verified).
  - `TestPublicOnlyUnblock`: unblocking a public-only server sets no `lan.` record and does not set an empty A record.
- [ ] **Step 2: Run** `go test ./internal/... -run PublicOnly`. Expected: FAIL.
- [ ] **Step 3: Implement.**
  - Wherever an A record would be set to `a.LANIP` / `srv.LANIP` while it is empty, call `DeleteA` instead.
  - Treat a server as having an address when `lan_ip != '' OR public_ip != ''`. This goes in the SQL of `ListStale`, `DeleteStale`, `ListInactive` and `Park`, and in `removeStale` and `unpark`.
  - Check the column name for the public IP in `store.go` (the `servers` table) and use it.
- [ ] **Step 4: Run** `go test ./...` and `go vet ./...`. Expected: PASS.
- [ ] **Step 5: Commit** with the message "Handle servers without a LAN IP in re-check, janitor, parking and unblock".

---

## yomi-server (`/Users/jesse/dev/yomi/yomi-server`)

### Task S1: `YOMI_HOSTING` setting

**Files:** Modify `internal/config/config.go`; Test `internal/config/config_test.go`

**Interfaces:**
- Produces:
  - `Config.Hosting string`, one of `"auto"`, `"home"`, `"public"`;
  - exported constants `HostingAuto`, `HostingHome`, `HostingPublic` in package `config`.

- [ ] **Step 1: Write the failing tests:**
  - extend `TestDefaults`: `c.Hosting == config.HostingAuto`;
  - `TestCustomValues`: `YOMI_HOSTING=public` gives `HostingPublic`;
  - `TestErrors`: add the cases `"YOMI_HOSTING": {"YOMI_HOSTING": "vps"}` and `"YOMI_HOSTING": {"YOMI_HOSTING": "public", "YOMI_ADVERTISE_IP": "192.168.1.10"}` (the error must contain `YOMI_HOSTING`; the second must also contain `YOMI_ADVERTISE_IP`).
- [ ] **Step 2: Run** `go test ./internal/config/`. Expected: FAIL.
- [ ] **Step 3: Implement** in `Load`, with the error texts from Global Constraints.
- [ ] **Step 4: Run** `go test ./internal/config/`. Expected: PASS.
- [ ] **Step 5: Commit** with the message "Config: YOMI_HOSTING (auto, home, public)".

### Task S2: Hosting detection

**Files:** Modify `internal/connect/lanip.go`; Test `internal/connect/lanip_test.go`

**Interfaces:**
- Produces:
  - `type Hosting struct { VPS bool; PublicIP string; Reason string }`;
  - `func DetectHosting(setting string) Hosting`, with `setting` = `config.Hosting`;
  - `Reason` is the text for the log: `"YOMI_HOSTING=public"`, `"YOMI_HOSTING=home"`, `"detected: only the public address 5.222.19.202"` or `"detected: LAN address 192.168.1.10"`.
- Internal: `func detectHosting(env lanEnv, setting string) Hosting`.

- [ ] **Step 1: Write the failing test** `TestDetectHosting`, a table over `lanEnv` fakes:

  | Default interface addresses | Setting | VPS |
  |---|---|---|
  | `192.168.1.10/24` | auto | false |
  | `5.222.19.202/32` | auto | true, PublicIP `5.222.19.202` |
  | `5.222.19.202/32` (plus `docker0` 172.17.0.1, which is not the default interface) | auto | true |
  | `172.17.0.2/16` (Docker bridge) | auto | false |
  | none, and udpLocal returns `10.0.0.5` | auto | false |
  | `5.222.19.202/32` | home | false |
  | `10.0.0.5/24` (NAT cloud) | public | true, PublicIP `""` |
  | no default route, and udpLocal returns `203.0.113.9` | auto | true |

  Also extend `TestDetectLANIP`: the "no private" error text contains both `YOMI_ADVERTISE_IP` and `YOMI_HOSTING=public`.
- [ ] **Step 2: Run** `go test ./internal/connect/ -run 'DetectHosting|DetectLANIP'`. Expected: FAIL.
- [ ] **Step 3: Implement.** Reuse the candidate collection of `detectLANIP`. Use `protocol.PublicIPv4(netip.Addr)` for "public".
- [ ] **Step 4: Run** the same command. Expected: PASS.
- [ ] **Step 5: Commit** with the message "Detect VPS hosting from the default-route interface".

### Task S3: Connect service in VPS mode

**Files:**
- Modify: `internal/connect/connect.go` (`Options`, `updateAddress` `:591-618`, error codes `:277-285`), `internal/connect/internet.go` (`noteAddressResultLocked`, `refusesInternet`)
- Test: `internal/connect/internet_test.go`

**Interfaces:**
- Consumes `Hosting` from S2.
- Produces:
  - `Options.VPS bool`;
  - `ErrCodeVPSUnsupported = "vps_unsupported"` (in `ConnectStatus.LastError`);
  - in VPS mode `Internet().LANSupported` is true (so `internetReason` passes) and `Internet().Port == cfg.Port`.

- [ ] **Step 1: Write the failing tests** with `newEnv(t)` and `e.service(Options{VPS: true})`:
  - `TestVPSAddressIsPublicOnly`: the fake records `AddressRequest{LANIP: "", Port: 8443, PublicPort: 8443}`. `DetectLANIP` is never called (pass one that `t.Fatal`s).
  - `TestVPSInternetAlwaysOn`: `Internet().Port == 8443`, with no `internet_port` setting.
  - `TestVPSOldConnect`: the fake answers `400 invalid_address_request`. `Status().LastError == "vps_unsupported"`.
- [ ] **Step 2: Run** `go test ./internal/connect/ -run VPS`. Expected: FAIL.
- [ ] **Step 3: Implement.**
  - In `updateAddress`: `if s.opt.VPS { req = protocol.AddressRequest{Port: s.cfg.Port, PublicPort: s.cfg.Port}; addr = fmt.Sprintf("public:%d", s.cfg.Port) }`.
  - Map `CodeInvalidAddressRequest` with `opt.VPS` to `ErrCodeVPSUnsupported` in `track`.
  - `Internet()` reports `Port: cfg.Port` and `LANSupported: true` when `opt.VPS`.
  - `SetInternetPort` returns an error (`ErrVPSFixed`, exported) in VPS mode.
- [ ] **Step 4: Run** `go test ./internal/connect/`. Expected: PASS.
- [ ] **Step 5: Commit** with the message "Connect service: public-only address in VPS mode".

### Task S4: Gates in VPS mode

**Files:**
- Modify: `internal/httpapi/api.go` (Config), `netclass.go:16-63`, `handler.go:118-146`, `admin_internet.go` (`internetJSON`, `internetReason`, `internetState`, `putInternetAdmin`, the internet-port handler), `internal/apierr/codes.go`
- Test: `internal/httpapi/vps_test.go` (new)

**Interfaces:**
- Produces:
  - `httpapi.Config.VPS bool`;
  - `internetJSON.VPS bool` (json `vps`);
  - API code `CodeVPSFixed = "vps_fixed"` (409): the setting is fixed in VPS mode.

- [ ] **Step 1: Write the failing tests** with `newEnv(t, func(c *Config){ c.VPS = true })`, address mode connect:
  - `TestVPSLoopbackIsLocal`: `withRemote("127.0.0.1:5000")` on `GET /admin/api/v1/setup` gives 200 over plain http.
  - `TestVPSPrivateIsOutside`: for each of `10.0.0.5`, `172.17.0.3`, `192.168.1.50`, `100.100.1.1`, a plain-http `GET /admin/api/v1/setup` gives 403 `https_required`.
  - `TestVPSAdminFromOutsideAfterSetup`: set up, sign in with `r.TLS` set and remote `203.0.113.7`. `GET /admin/api/v1/libraries` gives 200.
  - `TestVPSInternetFixed`:
    - `GET /admin/api/v1/internet` has `vps: true`, `adminEnabled: true`, `adminChangeable: false`;
    - changing the admin switch gives 409 `vps_fixed`;
    - changing the internet port gives 409 `vps_fixed`.
  - `TestHomeUnchanged`: the same private-remote request without VPS gives 200.
- [ ] **Step 2: Run** `go test ./internal/httpapi/ -run 'VPS|HomeUnchanged'`. Expected: FAIL.
- [ ] **Step 3: Implement.**
  - Locality: `(a *API) localAddr(ip)` returns loopback only when `a.cfg.VPS`, and the existing rule otherwise. Use it in `adminLocal` and `localClient`. `isRemote` may stay on the generic rule, because on a VPS remote viewers are remote anyway.
  - `internetOn`: VPS and mode connect gives true.
  - `adminFromOutsideAllowed`: VPS gives true.
  - `AdminChangeable`: `!a.cfg.VPS && !a.outside(r)`.
  - `internetReason`: in VPS mode skip the `LANSupported` check.
  - The two put handlers return 409 `vps_fixed` in VPS mode.
  - Add the code to `codes.go` with a doc comment.
  - Add `errors.vps_fixed` and `errors.vps_unsupported` to `en.json` and `nl.json`. `vps_unsupported` is also shown as the Connect status error.
- [ ] **Step 4: Run** `go test ./internal/httpapi/` and `cd web/admin && npm test`. Expected: PASS.
- [ ] **Step 5: Commit** with the message "VPS mode: loopback-only local, internet and admin-from-outside fixed on".

### Task S5: Setup token

**Files:**
- Create: `internal/httpapi/setup_token.go`
- Modify: `handler.go` (`adminGate`), `admin.go` (`setup` handler, `:258-333`)
- Test: `internal/httpapi/setup_token_test.go`

**Interfaces:**
- Produces:
  - `func (a *API) SetupToken() string`: `""` when there is none, which is the case outside VPS mode or after setup;
  - `a.setupToken` is set in `New` when `cfg.VPS` and no administrator exists.

- [ ] **Step 1: Write the failing tests.** VPS env, remote `203.0.113.7`, `r.TLS` set, the token taken from `e.api.SetupToken()`:
  - `TestSetupTokenRequiredFromOutside`: no token on `GET /admin/api/v1/setup` gives 403 `admin_lan_only`.
  - `TestSetupTokenHeaderOpensSetup`: with header `X-Yomi-Setup`, `GET /setup`, `GET /session`, `GET /rating-systems` and `POST /setup` give 200, 200, 200 and 201.
  - `TestSetupTokenNotForOtherAdminAPI`: a valid token on `GET /admin/api/v1/libraries` gives 403 `admin_lan_only`.
  - `TestSetupTokenLinkSetsCookie`: `GET /admin/?setup=<t>` gives 303 to `/admin/`, with `Set-Cookie: yomi_setup=<t>; Path=/admin; HttpOnly; Secure; SameSite=Strict`. A static file request with that cookie gives 200.
  - `TestSetupTokenWrongCostsLimit`: 5 wrong tokens, then the right one, gives 429 `rate_limited` (shared with `setupLimit`).
  - `TestSetupTokenGoneAfterSetup`: after `POST /setup`, `SetupToken() == ""`, the old token gives 403, and the response clears the cookie (`Max-Age=0`).
  - `TestNoSetupTokenAtHome`: without VPS, `SetupToken() == ""`.
- [ ] **Step 2: Run** `go test ./internal/httpapi/ -run SetupToken`. Expected: FAIL.
- [ ] **Step 3: Implement.**
  - The token is `crypto/rand`, 32 bytes, `base64.RawURLEncoding`, stored in an `atomic.Pointer[string]`.
  - In `adminGate`, before the 403: if `a.cfg.VPS && r.TLS != nil && setupAllowedPath(r) && a.validSetupToken(r)`, pass.
  - For `?setup=`: when the token is valid, set the cookie and redirect. When it is wrong, `setupLimit.hit` then 403.
  - In `setup`, on success, clear the token and add the expiring cookie.
- [ ] **Step 4: Run** `go test ./internal/httpapi/`. Expected: PASS.
- [ ] **Step 5: Commit** with the message "One-time setup link for the first start in VPS mode".

### Task S6: Wiring in main and the setup link in the log

**Files:**
- Modify: `cmd/yomi-server/main.go`, `cmd/yomi-server/address.go`
- Create: `cmd/yomi-server/vps.go`
- Test: `cmd/yomi-server/vps_test.go`

**Interfaces:**
- Consumes: `connect.DetectHosting` (S2), `Options.VPS` (S3), `httpapi.Config.VPS` (S4), `api.SetupToken()` (S5).
- Produces:
  - `func vpsAddressMode(stored string, customURL string) string`: VPS with a custom URL gives `custom`, otherwise `connect`;
  - `func setupLink(base string, token string) string`: `base + "/admin/?setup=" + token`;
  - `func watchSetupLink(ctx, log, ready func() (base string, ok bool), token func() string)`: polls every 10 s, logs `"waiting for the certificate before showing the setup link"` once, then `"setup link (valid until the first administrator exists)"` with attribute `url` once, and stops when the token is empty.

- [ ] **Step 1: Write the failing tests:**
  - `TestVPSAddressMode`: `("unset","")` gives `connect`, `("unset","https://x.example")` gives `custom`, and `("connect","")` gives `connect`.
  - `TestSetupLink`: `("https://abc.yomi.direct:8098", "T")` gives `https://abc.yomi.direct:8098/admin/?setup=T`.
  - `TestWatchSetupLinkWaitsForReady`: a fake `ready` that turns true on the 2nd call, and a capture logger. The waiting line appears once and the link line once.
- [ ] **Step 2: Run** `go test ./cmd/yomi-server/ -run 'VPS|SetupLink'`. Expected: FAIL.
- [ ] **Step 3: Implement the wiring in `main.go`.**
  - After `config.Load`: `h := connect.DetectHosting(cfg.Hosting)`, then log `"hosting"` with `mode` (`vps`/`home`) and `reason`.
  - When `h.VPS`, log one line "VPS mode: registering with Yomi Connect for a certificate and the setup link", and:
    - pass `addressMode = vpsAddressMode(...)` and store it the way `resolveAddressMode` does;
    - pass `connect.Options{..., VPS: h.VPS}` in the factory;
    - set `httpapi.Config{..., VPS: h.VPS}`;
    - skip the "no address … Yomi Connect stays off" line;
    - start `watchSetupLink`. `ready` returns the custom URL when the address mode is custom. Otherwise it returns `https://<Hostname()>:<port>` once `Status().CertificateExpiresAt != nil && Internet().Active`.
- [ ] **Step 4: Run** `go test ./...` and `go vet ./...`. Expected: PASS.
- [ ] **Step 5: Commit** with the message "Wire VPS mode: hosting log, forced address mode, setup link in the log".

### Task S7: Admin screen in VPS mode

**Files:**
- Modify: `web/admin/src/pages/InternetSection.tsx` (`:145`, `:159`, `:178`), the onboarding address step (find it via `router.tsx:117-120`), `web/admin/src/i18n/en.json`, `nl.json`, the internet type in `web/admin/src/api/`
- Test: the existing Vitest file next to `InternetSection.tsx`, or a new `InternetSection.test.tsx`

- [ ] **Step 1: Write the failing test.** For `vps: true`:
  - InternetSection shows the text `internet.vps` ("This server runs on a VPS: it is always reachable over the internet, and the admin screen is available from outside. Both are fixed.");
  - it renders neither the internet switch nor the admin switch;
  - the address step shows `onboarding.address.vps` instead of the three choices.
- [ ] **Step 2: Run** `cd web/admin && npm test`. Expected: FAIL.
- [ ] **Step 3: Implement.** Add the `vps` field to the type and render the texts above, with Dutch translations.
- [ ] **Step 4: Run** `npm test && npm run typecheck`. Expected: PASS.
- [ ] **Step 5: Commit** with the message "Admin screen: VPS mode in the internet section and the address step".

### Task S8: README

**Files:** Modify `README.md`

- [ ] **Step 1: Add the section `## Hosting on a VPS`** after "Installing the Linux binary", and link it from "Choose how to install". It covers:
  - who it is for: no server at home, or a seedbox with root such as swizzin;
  - that shared seedboxes without root are not supported;
  - requirements: IPv4, the port open in the provider's firewall, host networking with Docker;
  - install with the binary or Docker, as in the existing sections;
  - finding the setup link: `journalctl -u yomi-server | grep "setup link"` or `docker compose logs | grep "setup link"`, after a few minutes;
  - `YOMI_HOSTING` for NAT clouds (AWS, GCP, Azure, Oracle), and `home` to override detection;
  - what is fixed in VPS mode;
  - the SSH tunnel as a fallback;
  - an own domain as an alternative.
- [ ] **Step 2: Update the rest of the README:**
  - "First start": add the setup link in VPS mode;
  - the environment-variable table: `YOMI_HOSTING`;
  - the error-code table: `vps_fixed`;
  - "Why a fixed IP": a VPS has a fixed IP.
- [ ] **Step 3: Check the anchors.** Run the Python anchor check from the previous plan (Task 5 Step 6). Expected: no missing anchors.
- [ ] **Step 4: Commit** with the message "README: hosting on a VPS".

### Task S9: End-to-end on the test VPS

This task needs a Connect deploy, and a deploy is an outward action. The executor stops and asks the user before deploying Connect or using a staging Connect.

- [ ] **Step 1:** With the user's go-ahead, deploy yomi-connect with C1 and C2 (or point `YOMI_CONNECT_URL` at a staging instance), and set `YOMI_ACME_STAGING=1` for the test.
- [ ] **Step 2:** On the reinstalled Hetzner VPS (Ubuntu 26.04), install the binary per README "Hosting on a VPS". Expected:
  - the log shows `hosting mode=vps`;
  - then the waiting line;
  - within minutes, the setup link.
- [ ] **Step 3:** Open the link in a normal browser and create the administrator. Expected:
  - the admin screen works over `https://<id>.yomi.direct:8098`;
  - `http://5.222.19.202:8098/admin/` gives 403 `https_required`;
  - the setup link no longer works;
  - the web version plays both test films.
- [ ] **Step 4:** Repeat with Docker Compose (host network). Write down every unclear README step and fix it; commit with the message "README: fixes from the VPS test".
