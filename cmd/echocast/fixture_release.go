//go:build !m2smoke

package main

import "echocast/internal/server"

func configureSmoke(cfg server.Config, _ int, _, _ bool) (server.Config, error) { return cfg, nil }
