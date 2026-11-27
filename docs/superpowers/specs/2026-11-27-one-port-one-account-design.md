# One port, one kind of account

Date: 2026-11-27. Status: approved (owner, 2026-11-27).
Builds on: [2026-11-25-users-web-friends-design.md](2026-11-25-users-web-friends-design.md), and **reverses** two of its decisions: "Admins and users stay separate accounts" (decision 10) and the anti-goal "The admin screen exposed to the internet" (the admin UI on its own LAN port).

## Intent

The owner wants one simple address at home and one account:

- At home: `http://192.168.2.13:8098/admin` and `http://192.168.2.13:8098/web`, on the server's IP, without a Connect name, a certificate or DNS. (Today the admin screen is on its own http port 8097 and the web app only on the https Connect name; going to the Connect name without a port lands on whatever else runs on 443, such as the Unraid login.)
- From outside, only when the owner turns it on: the web app (and TVs) on `https://<id>.s.yomi.watch:<port>/web/…`, and, with a second switch, the admin screen there too.
- One account per person. A server administrator is a user with an extra right, not a second account with its own sign-in.

The app is not deployed anywhere yet: **no data migration, no redirects from old ports or paths, no backward compatibility.** The schema may change freely; existing test databases are wiped.

## Goals

1. The server listens on **one port** (default 8098) that speaks **plain http and https** on the same socket.
2. `/admin/` (admin UI and `/admin/api/v1`) and `/web/` (web app) are both served on that port; the TV API stays at `/api/v1`.
3. **Both are LAN-only by default.** Two internet switches:
   - **Web and TVs** (today's *Bereikbaar via internet*: router port forward + Connect points the name at the public IP).
   - **Admin**: only possible while the first is on; off by default; can only be changed from the home network; shown with a warning.
4. **One account type.** The `admins` table goes; `users` get a **server admin** right. A strong password is the only protection for admin from outside (lockouts as today); no second factor.

## Non-goals

- Two-factor authentication, passkeys.
- Migrating data from older schemas; redirects from port 8097, from `/` paths of the old web app, or from `/admin/signin`.
- Changing the TV API paths (`/api/v1/...`) or the TV app.
- Roles between administrators (every server admin can do everything, as today).

## Anti-goals (a failure even if it works)

- The admin screen or admin API reachable from outside without the admin switch on, including through a reverse proxy.
- Plain http accepted from outside the home network (passwords in the clear over the internet).
- A user without the server admin right getting any admin API access.
- Losing the DNS-rebinding protection (Host checks) now that the admin screen shares the TV port.

## Constraints (from the project)

- The TV app runs on `https://tv-app.yomi.watch` and may only call **https** servers (mixed content), with a valid certificate: the TV API must stay https on the Connect name (design 2026-11-21).
- Before an address is chosen there is no certificate; the first setup must work over plain http on the LAN.
- `__Host-` cookies require `Secure`, which browsers refuse over plain http (`http://192.168.x.x` is not a secure context). Camera access (*Scan QR code*) also needs a secure context, so on `http://<ip>` the code must be typed.
- Browsers share cookies across ports of one host name, and treat other ports of the same name as *same-site*: `SameSite=Strict` does not protect against another service on the same name (for example Unraid on 443 under the Connect name).
- Paired TVs store the server URL including the port; Connect registers `<lan ip>:<port>`.

## Approaches

**One port**

- **A (chosen): one listener, TLS sniffed on the first byte.** A TLS ClientHello starts with byte `0x16`; anything else is plain http. TLS connections are served with the existing TLS config (certmagic, or none in custom-URL mode); plain connections with the same handler. Keeps the IP address at home and https for TVs and outside, on one port.
- B: https only on that port. Then home access needs the Connect name; the owner's `http://<ip>` wish is lost.
- C: two listeners (http and https) on two ports. That is today's split, rearranged; not one port.

**Accounts**

- **A (chosen): one `users` table with a server-admin flag.** Users already have sessions, the stronger lockout (per source plus global), invitations and password links. An administrator is a user in a household with the flag on.
- B: keep `admins` and link each to a user. Two sources of truth for one person, more code, no gain.

## Decisions

### Order of the work

Two plans, each shippable with all tests green:

- **Part 1: one port** (decisions 13–22). The existing admin accounts and their sign-in keep working, now on the one port at `/admin/` (the `yomi_admin` cookie, `Path=/admin`, no `Secure`, LAN-only). The *Beheer* switch is built here too; it gates the existing admin sign-in.
- **Part 2: one kind of account** (decisions 1–12): admins become users, one sign-in page.

(Builder's call, recorded: one port first, because part 2's single sign-in needs `/admin` and `/web` on one origin.)

### Accounts (part 2)

1. `users` gets `is_admin` (0/1). Only a **whole-household** user (`profile_id IS NULL`) can be server admin (CHECK). It is independent of `can_manage` (household manager): server admin implies every right anyway.
2. The tables `admins` and `admin_sessions` and the columns `users.created_by_admin` and `invitations.created_by_admin` are removed; `created_by_user` covers every creator. `pairing_codes.claimed_by_user_id` and `devices.paired_by_user_id` are then always a user (NULL only for "unknown/removed").
3. `users` gets `must_change_password` (0/1), set by the reset CLI (decision 8). While set, the session only allows sign-out, `GET me` and changing the password (like the admin gating today).
4. Password rules: the user rules (minimum 10 characters) for everyone.
5. **First start:** `POST /admin/api/v1/setup` creates the first user with `is_admin = 1` in household 1 (renamed per setup language, as today) and signs them in. "Set up" means: a user with `is_admin = 1` exists (also for migration v14's test and `GET /setup`).
6. **Admin API auth:** the user session (decision 11) plus `is_admin = 1`; otherwise `403 admin_required` (new code). The admin cookie `yomi_admin` goes.
7. Granting and revoking: on the *Gebruikers* page a switch **Serverbeheer** per whole-household user, only for server admins. Nobody can revoke their own right, and the last server admin can be neither revoked nor deleted (as `Delete` refuses today). Events `admin_granted` / `admin_revoked` (`{username, byUser}`) replace `admin_added` / `admin_removed`. The *Beheerders* page goes.
8. `yomi-server reset-password <username>` works on users: a temporary password, `must_change_password = 1`, sessions revoked, lockout cleared (today's admin behaviour). It prints the home address `http://<ip>:<port>/web/login`.
9. Naming in the UI: **Serverbeheer** (server admin) versus the existing **Mag beheren** for a household, which becomes **Huishouden beheren** so the two are not confused.

### Sign-in and sessions (part 2, except 13)

10. One sign-in page: the web app's `/web/login`. `/admin/` without a session sends the browser there with a return path (`/web/login?next=/admin/…`, only same-origin paths starting with `/admin/` or `/web/`). The admin UI's own sign-in and setup pages: sign-in goes; **setup stays in the admin UI** (`/admin/setup`), because it runs before any account exists.
11. One session per origin for `/web` and `/admin`: a `user_sessions` row (with its browser device, as today).
    - On a **secure origin** the cookie is `__Host-yomi_session` (`Secure; HttpOnly; SameSite=Strict; Path=/`).
    - On plain http it is `yomi_session` (`HttpOnly; SameSite=Strict; Path=/`, no `Secure`). The server only reads the cookie that matches the request's origin.
    - **The request's origin** (also for decision 13): `https://<host>` for a TLS connection; in custom-URL mode, a request whose `Host` is the custom URL's host has the custom URL's origin (scheme, host, port), because the proxy terminated TLS; otherwise `http://<host>`. `X-Forwarded-Proto` is not read.
12. The web app shows a **Beheer** link (to `/admin/`) for server admins. Password change and sign-out live in the web app (`/web/account`); the admin UI links there.
13. (Part 1.) **Origin check** for every state-changing request with a cookie (non-GET/HEAD on `/admin/api/` and `/api/v1/web/`): `Origin` must equal the request's own origin (scheme, host and port), else `403 origin_mismatch`. This closes the same-site-across-ports gap (constraint above). The existing JSON-only rule stays.

### One port (part 2)

14. `YOMI_PORT` (default 8098) replaces `YOMI_HTTP_PORT` and `YOMI_HTTPS_PORT`. The listener opens at start, also before an address is chosen. The server still contacts nobody until an address is chosen; before a certificate exists, TLS handshakes fail and only plain http works.
15. **Sniffing:** per accepted connection, peek the first byte with a short read deadline. `0x16` → TLS with the current TLS config (certmagic in Connect mode; in custom-URL mode there is none, the connection is closed). Otherwise plain http.
16. **Plain http only from the home network.** A plain-http request from outside (decision 19's definition) gets `403 https_required` (new code). The only exception: in custom-URL mode, a request whose `Host` is the custom URL's host (it came through the user's proxy, which terminated TLS). A plain-http request on any other host from outside is refused, so a router forward straight to the port never takes passwords in the clear.
17. Paths on the port:
    - `/api/v1/...`: TV API and web API (unchanged paths, CORS as today).
    - `/admin/` and `/admin/api/v1/`: admin UI and admin API (no CORS).
    - `/web/`: the web app (Vite `base: "/web/"`, router base `/web`, service worker and manifest scope `/web/`).
    - `/` → `/web/` (a plain redirect within the same version, not a compatibility redirect).
18. **Host checks** (DNS rebinding) on every browser request, as `knownHost` does today: IP literals, names without a dot, `.local`, the Connect name, the custom URL's host, `YOMI_ADMIN_HOSTS`. The Connect LAN name (`lan.<id>…`) stays for TVs only (`wrong_address` for browsers). The 308 redirect of browser pages to the web URL in Connect mode goes: `http://<ip>` must keep working.
19. **The two internet switches** (Connect mode):
    - *Web en tv's*: today's `internet_port` setting (router port forward, Connect points the name at the public IP). Off: every request from outside gets `403 internet_off` (as today).
    - *Beheer*: a new setting `internet_admin` (0/1). Only accepted while *Web en tv's* is on, and only from a local client (`403 admin_lan_only` otherwise). Turning *Web en tv's* off also turns *Beheer* off. Off: `/admin/` and `/admin/api/` from outside get `403 admin_lan_only` (as the admin port today). On: allowed over https.
    - **"From outside"** uses one rule for the internet gate, the admin gate and decision 16: today's strict admin rule (`adminLocal`, `internal/httpapi/netclass.go`). Local means a loopback, private, link-local or CGNAT peer; with a peer in `YOMI_TRUSTED_PROXIES`, the rightmost untrusted `X-Forwarded-For` entry decides; `X-Forwarded-For` or `Forwarded` from an untrusted peer fails closed (outside). The looser `tvClientIP` rule is no longer used for these gates (it may stay for rate-limit keys).
20. **Custom-URL mode** (own reverse proxy): the port speaks plain http to the proxy. A request whose `Host` is the custom URL's host counts as **from outside** for the admin rule, whatever the peer address, unless the *Beheer* switch is on. (The proxy is usually on the LAN, so its peer address would otherwise look local and expose the admin screen.) The *Web en tv's* switch is not offered in custom mode (the proxy decides, as today); the *Beheer* switch is. The README states the requirement: the proxy must pass the original `Host` (Nginx Proxy Manager, SWAG and Caddy do by default; plain nginx needs `proxy_set_header Host $host`). A proxy that rewrites `Host` to the server's IP is out of scope and documented as unsafe.
21. Links the server builds use `/web/`: invitations `…/web/invite/<token>`, password links `…/web/password/<token>`. Yomi Connect's pages (`yomi-connect/internal/web/static/servers.js`: `pairTarget` and `signInTarget`) open `${server}/web/pair?code=…` and `${server}/web/login`.
22. Healthcheck: `http://127.0.0.1:<port>/admin/api/v1/setup`. Dockerfile `EXPOSE 8098`; the Unraid template gets one port and `WebUI http://[IP]:[PORT:8098]/admin/`; README updated (ports, first start, internet access, reverse proxy).

## Left to the builder

- How to structure the sniffing listener (a `net.Listener` wrapper that hands each connection to the TLS or plain path is fine) and the read deadline (a few seconds).
- Order of the middleware (host check, internet gate, admin gate, Origin check), as long as every rule above holds; tests for each anti-goal.
- Whether the admin UI's *Mijn account* page disappears or shows a link to the web app.
- Edge rules such as: deleting a household or changing a user's binding must not remove the last server admin.
- Splitting the work into plans: part 1 (accounts and sign-in, decisions 1–13) before part 2 (one port, 14–22), each shippable with all tests green; the e2e helpers (`web/admin/e2e/server.ts`, `web/app/e2e/setup.ts`) follow each part.
- Rewriting the schema: the migrations may be squashed into one new `schema.sql` (no installs to migrate), or changed in a new step; either is fine as long as a fresh database ends up with the schema above.
