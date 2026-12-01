// Command schemaversion prints the database schema version this build
// migrates to; deploy/package.sh writes it to SCHEMA_VERSION in the
// tarball, so "yomi-server update" knows whether a release can open a
// database before installing it.
package main

import (
	"fmt"

	"github.com/yomiwatch/yomi-server/internal/db"
)

func main() {
	fmt.Println(db.LatestVersion())
}
