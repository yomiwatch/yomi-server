// Package selfupdate checks and installs a release of the Linux binary for
// "yomi-server update".
package selfupdate

// PublicKeys are the base64 ed25519 public keys a release's SHA256SUMS.sig
// must be signed with: the key in the release-signing environment and an
// offline backup key. Filled in by the owner (docs/releasing.md, "One-time setup").
// While empty, "yomi-server update" refuses: this build cannot verify
// updates. A new key is added here in one release before it signs one.
var PublicKeys = []string{
	"IhQbDVN4Nv4W0GuyGA3xsaaeR5mqfg+SdS7zspUcsUo=", // CI: the release-signing environment
	"Msf1HqgCG1Ncn5TR9Ihmvx2DoMtQDwBvPAJh/F/kvpg=", // backup, kept offline
}
