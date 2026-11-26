# Part 3 follow-ups (reachable over the internet)

Collected when part 3 finished (2026-11-26). Owner decisions, rulings, deploy notes and deferred minor review findings.

## Before deploying

- Deploy order: Yomi Connect, then the server, then the TV app.
- On the Connect VPS re-run `deploy/setup-vps.sh` (the service sandbox now allows public egress for the reachability and proof checks) and check that `systemctl show -p IPAddressDeny yomi-connect` lists 192.168.0.0/16 and not `any`. Without it every check returns `timeout`.
- Create the `abuse@yomi.watch` mailbox and file the Public Suffix List request for `s.yomi.watch` (TXT `_psl.s.yomi.watch` in Connect's PowerDNS zone).
- Run the owner's router checklist in the part 3 plan (Task 11).

## Owner decisions and rulings

- Owner decisions (2026-11-26): (1) NAT-loopback failure warns, does not block; (2) external port default 8098, others allowed with re-share warning; (3) IPv4 only; (4) 100.64/10 counts as LAN for the admin port; (5) 50 failures per username across sources in 15 min accepted; (6) don't wait for the PSL; owner submits the PSL request.
- Ruling: servers registered before part 3 must get their lan.<id> record on the first address update after deploy — write the LAN A record when the LAN IP changed OR it was never written (track it in the store) — TVs depend on the LAN name — cost if wrong: one extra DNS call per server once.
- Ruling: reachability dials the signed request's own source IPv4 (never a body value) on the port the server asks for, before internet access is on — my dispatch note (stored IP/port only) was stricter than the plan and would break the check-before-enable flow; a server can only probe its own public IP, 10/h per server — cost if wrong: someone behind a shared CGNAT IP could probe that shared IP's ports 10×/h.
- Ruling: the TV-port Host allow-list applies to web pages, /api/v1/web/* and cookie-authenticated requests only; the bearer-token TV API accepts any Host — the check defends browsers against DNS rebinding, a bearer request needs the token anyway, and TVs paired via 'Adres zelf invoeren' with an arbitrary dotted name must keep working — cost if wrong: an unknown Host can reach the bearer API (still needs a valid token).
- Ruling (2): in Connect mode with internet access off, the TV port refuses clients that are not local (403/close) so a forgotten router rule exposes nothing; the off dialog and README tell the owner to remove the forward; leaving Connect mode while internet is on first sends an address update without a public port (DNS back to LAN) before stopping — cost if wrong: a remote client of a custom-URL proxy is unaffected (proxy is local).
- Ruling (4): admin requests carrying X-Forwarded-For from a peer not in YOMI_TRUSTED_PROXIES are refused (admin_lan_only); a trusted proxy's request without X-Forwarded-For is refused — fail closed — cost if wrong: an owner with an untrusted proxy in front of the admin must add it to YOMI_TRUSTED_PROXIES.
- Owner decision item 5 (2026-11-26): kill switch + abuse contact + PSL priority, AND only allow the public exposure for servers that really run Yomi.
- Ruling (item 5 design): the abuse vector is the PUBLIC A record (a private-IP name can't serve phishing to the internet). Connect publishes the public A record only after verifying the public endpoint is this Yomi server: Connect dials the request's source IP:port over TLS, requires the server's certificate for <id>.s.yomi.watch, calls a proof route with a fresh nonce and checks an Ed25519 signature with the server's registered key; re-verified periodically (daily) and on every public-port change; failure → the name points back at the LAN IP. Plus an operator command `yomi-connect block <id>` (removes both records, refuses the server's signed requests, blocks pairing claims) and `unblock`, and an abuse contact documented in Connect's README/deploy files — cost if wrong: an extra round-trip before going public; a server behind a broken TLS path stays LAN-only.

## Deferred minor findings

- Task 1: minor (deferred): **internal/api/janitor.go:96 (unchanged code; risk created by this diff).** The stale-server janitor deletes only `<id>.<zone>`, never `l
- Task 1: minor (deferred): **client/client.go:243.** `http.DefaultTransport.(*http.Transport)` panics in `client.New` if an embedding program (yomi-server, or its t
- Task 1: minor (deferred): **internal/api/api.go:578-582.** The doc comment on `setLANAddress` is wrapped oddly after the fix commit ("(a new / port alone is only s
- Task 1: minor (deferred): **internal/api/api_test.go:921.** `TestPublicAddressRefusesNonPublicSource` checks that `A(id)` is still empty on a fresh server. The bri
- Task 2: minor (deferred): internal/api/reach.go:503. Defense in depth: also refuse to dial Connect's own public address(es), for example through an optional `Confi
- Task 2: minor (deferred): internal/api/reach_test.go. Nothing tests the global 1000/h cap: that it answers 429 and that invalid requests do not count against it. A
- Task 2: minor (deferred): internal/api/reach_test.go:687. The "timeout" case returns `context.DeadlineExceeded` from the stub immediately. No test exercises a real
- Task 2: minor (deferred): internal/api/reach.go:529-530. Dial errors other than ECONNREFUSED (EHOSTUNREACH, ENETUNREACH, ECONNRESET) are reported as `timeout`. Thi
- Task 3: minor (deferred): internet.go:79-81: `SetInternetPort` writes the DB row and then sets `s.internetPort` under two separate locks. Two concurrent calls (A=9
- Task 3: minor (deferred): internet.go:110-114 / connect.go:584-588: `internetErr` is only cleared by a successful update. Suppose internet access fails (`no_public
- Task 3: minor (deferred): internet.go:126-134: any `*client.Error` clears `active`/`publicIP`, including a 5xx or `invalid_signature`, after which Connect's DNS mo
- Task 3: minor (deferred): Legacy Connect with internet on (TestLegacyConnectHasNoLANName): `Active=false` and `LastError=""`, and `updateAddress` keeps sending the
- Task 3: minor (deferred): internet_test.go:180-198 `TestCertificateCoversLANName` mostly duplicates the updated `TestTLSConfigManagesName` (acme_test.go:116). The 
- Task 3: minor (deferred): internet_test.go:116-123 and 200-218 depend on wall-clock sleeps (100 ms / 50 ms). `TestNoRefreshWhileInternetOff` asserts "exactly one" 
- Task 3: minor (deferred): Test output is not pristine: the reported slog WARN/INFO lines reach stderr through `slog.Default`. The noise predates this task, but the
- Task 4: minor (deferred): reach.go:197-225: the default `ownCertificate` (certCache, picks the best by NotAfter, parses a nil Leaf) is never exercised by a test. E
- Task 4: minor (deferred): reach_test.go:362 duplicates `fingerprintOf` (reach.go:191). The test could call the production helper, which makes the format agreement 
- Task 4: minor (deferred): Untested branches: the unknown Connect result (reach.go:277), a successful dial followed by a failed handshake, the loopback timeout, and
- Task 4: minor (deferred): reach.go:244: there is no local timeout on the Connect call. If the client has no timeout of its own, a hanging Connect would hold the ca
- Task 4: minor (deferred): reach_test.go:434 reads `e.fake.reachPort` without holding `fake.mu`. It is safe in practice because the request has completed, but the o
- Task 5: minor (deferred): **The fake hides the real service's cached port, so in custom mode GET /internet reports internet access as on.** (helpers_test.go diff 1
- Task 5: minor (deferred): **`addrMu` is held during a network call to Connect.** (admin_internet.go diff 601-615)
- Task 5: minor (deferred): **Leaving Connect for "not set up" leaves `<id>.s.yomi.watch` pointing at the public IP.** This is the implementer's own concern.
- Task 5: minor (deferred): **Typographic inconsistency in en.json.** (web/admin/src/i18n/en.json diff 1279-1280) The new texts use a curly `’` ("isn’t", "can’t"), w
- Task 6: minor (deferred): **`helpers_test.go:569-572`: the default Host in tests is now always the Connect name, so no test exercises an IP Host on the TV API in C
- Task 6: minor (deferred): **`tv_guard.go:34`: the condition mixes `||` and `&&` without parentheses.** `a.address().mode != AddressConnect || strings.HasPrefix(p, 
- Task 6: minor (deferred): **`admin.go` (knownHost) / `tv_guard.go:82` (hostName): small structure points.**
- Task 6: minor (deferred): **`tv_guard.go:38-42`: WebURL is parsed on every non-API request in Connect mode.** It is cheap, so this is not worth changing unless Web
- Task 6: minor (deferred): browser bearer request without cookie is not Host-checked (needs a valid token)
- Task 7: minor (deferred): netclass_test.go: no admin-level test with a mapped X-Forwarded-For (e.g. `::ffff:203.0.113.7` via a trusted proxy). forwardedFor unmaps 
- Task 7: minor (deferred): api.go:515 (existing code, now security-relevant): when X-Forwarded-For holds only trusted-proxy addresses, or the header is missing, adm
- Task 7: minor (deferred): README Ports paragraph: it could state that on Docker bridge the check sees the gateway, so a port published to the internet is not prote
- Task 7: minor (deferred): Report says "v4-in-v6 unmapped (and in forwardedFor)": forwardedFor was not changed in this diff (it already unmapped). The claim is inac
- Task 8: minor (deferred): **The cross-source cap can be reset by evicting its entry.**
- Task 8: minor (deferred): **`checkSessionPassword` finishes its reservation without `defer`.**
- Task 8: minor (deferred): **`lockedOut` duplicates `endUserSession`, and one error path leaves the cookie set.**
- Task 8: minor (deferred): **Token-view traffic can flush login counters.**
- Task 8: minor (deferred): **Test gaps.**
- Task 9: minor (deferred): InternetSection.test.tsx: no test that the loopback warning is absent when loopback is `ok`. If `onMessage` (InternetSection.tsx:482) war
- Task 9: minor (deferred): InternetSection.test.tsx: the "Change port" flow (enabled, port field edited, `portChanged` button, PUT with the new port) has no test. T
- Task 9: minor (deferred): InternetSection.tsx:469: `ask("on")` silently returns on an invalid port, so clicking the switch does nothing. The port field shows an er
- Task 9: minor (deferred): InternetSection.tsx:511: `t("internet.unavailable.${reason}")` shows the raw key for a reason the server adds later. Guard with `hasKey` 
- Task 10: minor (deferred): connectFlow.ts:~450-451 and pickBase.ts:125. The 3 s timeout is shared by the LAN exchange, which is not idempotent, and by the read-only
- Task 10: minor (deferred): app.ts:847. `setApi(tv)` now happens only after a base answers, where before it ran before the request. If any screen reads `api()` while
- Task 10: minor (deferred): Test gap: no test for an ApiError (for example 401) from the LAN base in start() (the 401 should go to clearPairing without trying the pu
- Task 10: minor (deferred): connectFlow.ts:450 repeats the `[lanUrl, serverUrl]` dedupe rule that serverCandidates already has (pickBase.ts:100-103). Use `serverCand
- Final: minor (deferred): Connect README overclaims "only servers that really run Yomi" — the proof shows the endpoint holds the registered key, not that it runs Yomi
- Final: minor (deferred): web address keeps the external port while the name still points at the LAN IP (unverified)
- Final: minor (deferred): failed address switch after internet port set to 0 leaves internet off
- Final: minor (deferred): check due at startup can fail no_proof, then waits 10 min
- Final: minor (deferred): global 1000/h check cap can be drained by ~100 attacker-registered servers
- Final: minor (deferred): client giving up mid-check records a failed check
