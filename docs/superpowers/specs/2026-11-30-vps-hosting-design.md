# Yomi Server on a VPS — design

## Intent

Some people want Yomi without running a server at home: they rent a VPS, or
they already have a seedbox in a data center with their media on it. Today
that fails in three places:

1. **Pairing.** Yomi Connect only accepts a private LAN address
   (`yomi-connect/internal/api/api.go:392`, `CodeInvalidLANIP`). A VPS has none.
2. **First start.** Before an address is chosen, the admin screen only answers
   on the home network (`internal/httpapi/handler.go`, `adminGate`,
   `internetGate`). On a VPS everyone is outside, including the owner.
3. **Admin afterwards.** "Admin screen from outside" can only be switched on
   from the home network (`AdminChangeable = !outside`).

The goal: install on a VPS, open the setup link from the log, and everything
works over https with a `<id>.yomi.direct` name: the admin screen, the web
version and pairing TVs.

**Target:** a VPS or seedbox server where the owner has root. That includes
servers set up with [swizzin](https://swizzin.ltd/), which installs as root on
a VPS or bare-metal server (Debian/Ubuntu) and runs its apps there. The owner
wants swizzin to be able to include Yomi later: a swizzin install script can
then install the release binary and the systemd unit, open the port, and rely
on VPS mode for https. Yomi then runs on its own port, as Jellyfin does in
swizzin without nginx.

## Decisions by the owner

- **Approach A:** a VPS mode in the server and in Yomi Connect, with a
  one-time setup link for the first start (not B "docs only, own domain", not
  C "first start through an SSH tunnel").
- **Detection:** automatic, with a setting to override. When the interface with
  the default route has no private IPv4 address but does have a public one,
  the server runs in VPS mode. `YOMI_HOSTING=public` forces VPS mode for clouds
  that use NAT (AWS, GCP, Azure, Oracle: a private address on the interface,
  the public IP in front of it).
- **Connect at first start:** in VPS mode the server registers with Yomi
  Connect at its first start, without anyone choosing an address, and says so
  in the log. This is an exception to "until an address is chosen the server
  contacts nobody", and holds only in VPS mode. Reason: the setup link must be
  https (the admin password is set through it), and the certificate comes
  through Connect.
- **Plain `http://IP:port` from outside stays refused** (`403 https_required`):
  passwords never cross the internet in the clear.
- **"Local" in VPS mode is loopback only.** Private, Docker bridge, link-local
  and CGNAT/Tailscale addresses count as outside. On a VPS they are other
  containers, other machines in the cloud's private network, or VPN peers, and
  none of them may create the first administrator without the token. Loopback
  stays local, so an SSH tunnel (`ssh -L 8098:127.0.0.1:8098`) keeps working as
  a way in. A reverse proxy on the same host is still handled fail-closed: a
  request with `X-Forwarded-For` from a peer that is not in
  `YOMI_TRUSTED_PROXIES` counts as outside (`adminLocal`, unchanged).
- **Only servers with root are supported.** Shared multi-tenant seedboxes
  without root (several customers on one machine) are not, because there
  loopback would also let other customers in.

## Goals

1. A server in VPS mode is reachable as `https://<id>.yomi.direct:<port>` for
   the admin screen, the web version and TVs, with a Let's Encrypt
   certificate through Connect, as today.
2. First start without an SSH tunnel: the log shows a one-time setup link;
   whoever opens it can create the first administrator.
3. The README gets a "Hosting on a VPS" section: binary or Docker (host
   network), the setup link, the firewall port, and what `YOMI_HOSTING` does.
4. The current "No network address found: set YOMI_ADVERTISE_IP" message
   disappears on a VPS. Where no address can be determined at all, the
   message names both ways out (`YOMI_ADVERTISE_IP` at home,
   `YOMI_HOSTING=public` on a VPS).

## Non-goals

- IPv6-only VPSes. Connect's records are A records, and the whole chain is IPv4.
- A VPS behind a provider firewall that the server cannot open. The README says
  to open the port; the server reports it when Connect's reachability check fails.
- An own domain on a VPS. That already works (`YOMI_CUSTOM_URL`) and gets a
  README pointer only.
- Docker bridge networking in VPS mode. Host networking is required (as at
  home); with bridge the server sees 172.x and does not detect a VPS
  (`YOMI_HOSTING=public` still works, if the port is published).
- Changes to how viewers outside the home are treated (quality, bandwidth):
  on a VPS everyone is outside, and the existing rules apply.
- Shared seedboxes without root (see Decisions).
- Serving Yomi under a subpath (`https://domain/yomi`, the way swizzin puts
  apps behind nginx). Custom URLs may not contain a path
  (`yomi-connect/protocol/validate.go:112`), and the TV app and the web version
  assume `/`. That is a separate project.
- The swizzin install script itself (a PR to the swizzin repository). It is a
  follow-up once VPS mode is in a release.

## Anti-goals

- Whoever finds the server first can make themselves administrator. The setup
  link must be secret, single-use and only valid until the first administrator
  exists.
- A home server that suddenly contacts Connect, or opens to the internet,
  because detection guessed wrong. Detection must only choose VPS mode when
  there is **no** private address at all (and no Docker bridge address).
- The name pointing at an IP the server does not own. Connect keeps taking the
  public IP from the request itself and keeps its reachability check.

## Design

### 1. Hosting mode in the server

- New setting `YOMI_HOSTING` with the values `auto` (default), `home` and
  `public`. Invalid values stop the server at start, like the other settings.
- `auto`: run the existing detection (`internal/connect/lanip.go`). It looks
  **only at the interface with the default route**. Other interfaces
  (`docker0`, a provider's private second network card) do not count, so a
  Docker host or a VPS with a private network is still detected.
  - A private address that is not the Docker bridge → home mode, as today.
  - No private address, and a public IPv4 on the default-route interface →
    VPS mode. A home machine with a public IPv4 directly on its main interface
    (a bridged modem) is then detected as a VPS. That is acceptable: it is
    directly on the internet. `YOMI_HOSTING=home` overrides it.
  - Anything else → home mode, with the existing error. The error text
    mentions both `YOMI_ADVERTISE_IP` and `YOMI_HOSTING=public`.
- `home`: never VPS mode, even without a private address.
- `public`: VPS mode, whatever the interface addresses are.
- The mode is decided once at start and logged ("hosting: vps (detected: only
  the public address 5.222.19.202)", or "(YOMI_HOSTING=public)").
- `YOMI_ADVERTISE_IP` together with `YOMI_HOSTING=public` is a contradiction:
  the server refuses to start with a clear message.
- `YOMI_CUSTOM_URL` on a server in VPS mode: no Connect, but the other VPS
  rules apply: loopback-only "local", admin from outside always on, and the
  setup link uses the custom URL (see 3). A **home** server with a custom URL
  is unchanged: no setup token, and the admin switch works as today.

### 2. Address and internet access in VPS mode

- The address mode is `connect` from the first start. It is stored as if the
  owner had chosen it, so the existing paths (certificate, renewal, status)
  run unchanged. The owner can still switch to an own address later.
- Internet access is always on, with the public port equal to `YOMI_PORT` (no
  router, so there is no port forwarding). The admin screen does not show the
  internet switch as changeable in VPS mode; it shows why.
- "Admin screen from outside" is always on and not changeable in VPS mode:
  otherwise the owner locks themselves out. The existing protection stays:
  https only, sign-in rate limits and lockouts.
- Address request to Connect: `AddressRequest{LANIP: "", Port: port,
  PublicPort: port}`. LANIP is left empty, which needs the protocol change
  below.

### 3. One-time setup link

- While no administrator exists and the server is in VPS mode (with Connect or
  with a custom URL; never in home mode), the server makes a random setup token: 32 bytes, base64url. It is kept
  only in memory and is new at every start. It is never written to disk or to
  the database.
- As soon as the https name works (the certificate is there), the log shows,
  once and with a clear prefix:
  `setup link (valid until the first administrator exists): https://<id>.yomi.direct:<port>/admin/?setup=<token>`.
  While the certificate is pending, the log says "waiting for the certificate
  before showing the setup link". With a custom URL, the link uses that URL.
- From outside, before setup:
  - `GET /admin/` with a valid `setup` parameter, or with the setup cookie,
    opens the admin screen.
  - The static files of the admin screen under `/admin/` need the setup cookie
    as well.
  - The only admin API calls allowed are `GET /session`, `GET /setup`,
    `POST /setup` and `GET /rating-systems` (the setup page loads it). They
    need the token, as a header `X-Yomi-Setup: <token>` or the cookie.
  - Every other admin call from outside gets `403 admin_lan_only` as today.
  - The admin screen takes the token from the URL into an HttpOnly, Secure,
    SameSite=Strict cookie scoped to `/admin` (name `__Host-yomi_setup` is not
    possible with a path; use `yomi_setup` with `Secure`), then removes it
    from the address bar (`history.replaceState`).
- A wrong token answers like a missing one (`403 admin_lan_only`). It counts
  against the existing per-address rate limits, so the token cannot be guessed.
- After `POST /setup` succeeds, the token is gone: it is cleared in memory and
  the cookie is deleted. From then on "admin from outside" (always on in VPS
  mode) and a normal sign-in apply.
- At home nothing changes: the first start from the home network needs no token.

### 4. Yomi Connect (repo yomi-connect)

- `PUT address`: a request with `LANIP == ""`, `Port` valid and
  `PublicPort == Port` is a **public-only** address. The public IP comes from
  the request (`clientIP`, as now), and must be a public IPv4
  (`CodeNoPublicIP` otherwise).
- It is verified with the existing reachability check (`verifyAddress`, the
  proof over TLS on the public IP and port). The A record `<id>` is set to the
  public IP only once the check succeeds. Until then there is no `<id>` record
  pointing anywhere else.
- `lan.<id>`: no record for public-only addresses (delete one if present). The
  stored address gets `LANIP = ""`, and `RecordIP()` and the janitor handle that.
- The response is as today (`Hostname`, `PublicCheck`, `PublicIP`).
  `LANHostname` stays empty for public-only.
- The certificate (ACME DNS-01 through Connect) needs no A record and works as
  today, before the reachability check.
- Protocol: no new fields. An empty LANIP is now allowed in exactly this shape.
  Every other combination keeps `invalid_address_request` / `invalid_lan_ip`.
  Older servers never send an empty LANIP, so they are unaffected.
- Order of deployment: Connect first, then a server release. A new server
  against an old Connect gets `invalid_address_request` (an empty LANIP falls
  through to the default case in `handleAddress`). The server shows that error,
  when it sent an empty LANIP, as "Yomi Connect does not support VPS hosting
  yet".
- Existing code that assumes a LAN IP must handle `lan_ip = ''`:
  - the janitor, which deletes servers that never set an address after 7 days;
  - the re-check fallback to the LAN IP;
  - `LANSupported` (the server's admin screen must not report
    `connect_unsupported` in VPS mode);
  - `Server.URL()` before the public address is verified.

### 5. Order of the first start in VPS mode

1. The server starts, detects VPS mode, registers with Connect (logged), and
   requests the certificate.
2. It sets the public-only address. Connect's reachability check needs the
   certificate. Until it passes, the server keeps retrying with the existing
   5-minute address loop, and right away after the certificate arrives.
3. With certificate and A record in place, the log shows the setup link.
4. The owner opens the link, creates the administrator and continues the
   normal onboarding (libraries; the address step shows "VPS: automatic via
   Yomi Connect" and is not a choice).

### 6. README

- New section "Hosting on a VPS", linked from "Choose how to install":
  - for whom: no server at home, or a seedbox;
  - requirements: an IPv4 address, the port open in the provider's firewall,
    and host networking with Docker;
  - binary or Docker, as in the existing sections;
  - then `journalctl -u yomi-server` / `docker compose logs` to find the setup
    link, and how long it takes (a few minutes for the certificate);
  - `YOMI_HOSTING` for NAT clouds;
  - an own domain as an alternative.
- "First start": the setup link in VPS mode.
- The environment-variable table: `YOMI_HOSTING`.
- The address and internet sections: what is fixed in VPS mode, and why.

## Testing

- **Server:**
  - unit tests for the detection table: private, public only, docker bridge,
    nothing, and the overrides;
  - config validation (invalid value, `public` + `ADVERTISE_IP`);
  - the setup-token gate: missing, wrong, right, after setup, at home without a
    token, rate limit;
  - "local" in VPS mode: loopback local; 10.x, 172.17.x, 192.168.x and 100.64.x
    outside; X-Forwarded-For from loopback without a trusted proxy outside;
  - the VPS-mode gates (internet and admin always on).
- **Connect:** API tests for public-only: accepted, `PublicPort != Port`,
  private source IP, the A record only after the check, no `lan.` record,
  switching from LAN to public-only and back.
- **By hand:** on the Hetzner test VPS (Ubuntu 26.04, a public IP on eth0),
  against a Connect build with the change:
  1. Install fresh with the binary and with Docker.
  2. Open the setup link from the log in a normal browser.
  3. Check the web version, and that `http://IP:8098` gets `403 https_required`.

## Left to the builder

- Where the hosting mode lives (config package vs. connect package) and how the
  httpapi gates read it.
- Exact wording of the log lines and the admin screen texts (nl/en, existing
  translation setup).
- How the admin screen reads the token and puts it in the cookie (a server-set
  cookie on `GET /admin/?setup=` is fine too).
- Migration of the stored settings when a server moves between home and VPS mode.
