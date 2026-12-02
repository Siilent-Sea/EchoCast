//go:build !linux && !windows && !darwin

package desktop

func shortcut(string, string, string, string) error { return ErrUnavailable }
func register(string, string) error                 { return ErrUnavailable }
