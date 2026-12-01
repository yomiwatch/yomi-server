// Package compat holds the server's API level.
package compat

// APILevel is the level of the API this server speaks to the TV app and to
// Yomi Connect. It starts at 1 and only goes up when an app would break
// without the new behaviour; a missing level (older servers) counts as 1.
//
// The 12-month rule: a server API level is supported by the TV app and
// Yomi Connect for at least 12 months after the release that raised it.
// A minimum is only raised after being announced (planned) in versions.json
// at least 12 months ahead, so a server that is kept reasonably up to date
// never stops working with the apps.
const APILevel = 1
