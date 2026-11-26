# Part 1 follow-ups (users and invitations)

Collected when part 1 finished (2026-11-26). Rulings and deferred minor review findings; none blocks part 2 unless listed under Part 2 checklist.

## Part 2 checklist

- rate-limit the user's own password change; refuse manage or new-household invitations created by users.

## Rulings made during part 1

- Ruling 1: Any SetBinding change (household, profile or manage) ends the user's sessions and deletes their browser devices (RevokeAll) — browser devices carry the user's profile lock, keeping them would leave a stale lock — cost if wrong: users re-login after an admin edit.
- Ruling 2: Part 1 does not touch yomi-tv (no gen-codes, no commit there); the TV never calls the new web routes, and part 2 moves the core and regenerates codes anyway — cost if wrong: yomi-tv's codes list stays stale until part 2.
- Task 4: Ruling: unknown library/household ids in request bodies answer 404 (library_not_found / household_not_found), not the plan's 400 — README defines both codes as 404 and existing body-id checks use 404 — cost if wrong: clients see 404 instead of 400 for a bad body id.
- Task 5: Ruling (Important #1): moving a profile to another household is refused with 409 while devices are locked to it or profile-only users are bound to it (new code `profile_has_dependents`, profiles section) — same rule as refusing to move a locked device; spec anti-goal + "lock must be a profile in the device's household" — cost if wrong: admin must unlock/rebind first.
- Task 6: Ruling: admin user/invitation routes use `auth` (refused during forced password change), not the plan's `gated` — `gated` is the wrapper that allows temp-password admins; every other resource route uses `auth` — cost if wrong: none (stricter).
- Task 7: Ruling (Important): cookie renamed to `__Host-yomi_user` (browser enforces Secure, Path=/, no Domain, so a sibling *.yomi.watch host cannot toss it); the plan's name `yomi_user` was a plan choice, not a spec value; s.yomi.watch is only applied for on the PSL (product design), so SameSite cannot be relied on against siblings — fix cors.go/README wording — cost if wrong: none functional.
- Ruling: the spec items "choose a profile lock when pairing from the admin screen" and "Devices list shows the lock and who paired it" go into the part-1 fix wave — spec requires them, small, and part 4 builds on them — cost if wrong: a slightly larger fix wave.
- Ruling: final-review "fix soon" UI minors (delete confirmation when /dependents failed; fixed "7 days" copy) included in the fix wave — cheap — cost if wrong: none.

## Deferred minor findings

- Task 3: minor (deferred): no lockout on ChangePassword — handler (part 2) must rate-limit like admin passwordLimit
- Task 3: minor (deferred): tests drop errors from CreateInvitation
- Task 3: minor (deferred): TestAcceptConcurrent serialised by single connection, cannot catch broken claim
- Task 3: minor (deferred): import grouping users.go
- Task 3: minor (deferred): library IDs not deduplicated in API (INSERT OR IGNORE)
- Task 4: minor (deferred): deleteLibrary's stopDisallowedPlays has no test
- Task 4: minor (deferred): refused POST /households doesn't check no row created
- Task 4: minor (deferred): N+1 household_libraries query in households()
- Task 4: minor (deferred): unwrapped doc comments catalog.go/admin_households.go
- Task 4: minor (deferred): names householdResp2 / householdName now vague
- Task 4: minor (deferred): Allowed false for nonexistent profile (safe direction)
- Task 5: minor (deferred): deleteProfile reads dependents via reader outside the delete transaction (race only affects the events/plays list)
- Task 5: minor (deferred): non-positive lockedProfileId → 400 invalid_json (consistent with decode)
- Task 6: minor (deferred): libraryIds silently ignored for existing household on POST /invitations
- Task 6: minor (deferred): updateUser check order for unknown user
- Task 6: minor (deferred): CreatedBy decoded as string in test, null not covered
- Task 6: minor (deferred): invitationCreators repeats open-invitation filter
- Task 6: minor (deferred): doc comment name householdName vs householdNameOf
- Task 6: minor (deferred): untested edge cases listed in task-6-review.md #7
- Task 7: minor (deferred): TOCTOU between AuthenticateFrom binding and device creation
- Task 7: minor (deferred): startUserSession failure after AcceptInvitation returns 500 with invitation consumed
- Task 7: minor (deferred): orphan cleanup "over a minute old" heuristic
- Task 7: minor (deferred): cookie requests don't touch browser device last_seen
- Task 7: minor (deferred): limiter refund happens before startUserSession, so a 500 also refunds
- Task 8: minor (deferred): ProfileDialog opens delete confirmation even when /dependents failed
- Task 8: minor (deferred): fixed "7 days" copy for password links/reissues
- Task 8: minor (deferred): device lock select keeps stale value after household change (server rejects)
- Task 8: minor (deferred): library checkbox markup duplicated in three places
- Task 8: minor (deferred): test gaps listed in task-8-review.md
- Task 8: minor (deferred): household choice hidden in AddLibraryDialog with one household
- Final: minor (deferred): refused ys_ writes (deletes browser device); profile delete no device_removed for browsers; claim lockedProfileId 0 → 404
