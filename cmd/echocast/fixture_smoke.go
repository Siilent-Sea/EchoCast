//go:build m2smoke

package main

import (
	"errors"
	"flag"

	"echocast/internal/server"
)

var smokeUpstream = flag.String("m2-smoke-upstream", "", "loopback fixture (m2smoke builds only)")

func configureSmoke(cfg server.Config, port int, noBrowser, noExit bool) (server.Config, error) {
	if *smokeUpstream != "" && (port != 0 || !noBrowser || !noExit) {
		return cfg, errors.New("smoke fixture requires an ephemeral port and no browser/auto-exit")
	}
	return server.WithSmokeFixture(cfg, *smokeUpstream)
}
