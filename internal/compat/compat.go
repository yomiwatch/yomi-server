// Package compat holds the server's API level.
package compat

// APILevel is the level of the API this server speaks to the TV app and to
// Yomi Connect. It starts at 1 and only goes up when an app would break
// without the new behaviour; a missing level (older servers) counts as 1.
//
// The compatibility rule for the minimum server API level that the TV app
// (MIN_SERVER_API_LEVEL) and Yomi Connect (minServerAPILevel) accept: the
// minimum server API level may only be raised to level L when the newest
// server release below L is at least 12 months old. Announce the raise
// first in versions.json (tv.planned / connect.planned with from) at least
// 3 months ahead; ship the raised constant only on or after from. A change
// that breaks servers below some level is only allowed together with
// raising the minimum above that level.
const APILevel = 1
