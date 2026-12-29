// Package packaging holds the systemd units and maintainer scripts that
// tools/mkdeb puts in the .deb.
package packaging

import "embed"

//go:embed droid-beacon-helper.socket droid-beacon-helper.service postinst prerm postrm
var Files embed.FS
