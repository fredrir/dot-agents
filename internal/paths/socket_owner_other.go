//go:build !unix && !windows

package paths

func socketOwner() string { return "user" }
