//go:build (linux && !desktop) || (!linux && !windows && !darwin)

package desktop

import "context"

func supported(string) bool                                                       { return false }
func runTray(context.Context, string, func() int, <-chan string, Actions, func()) {}
