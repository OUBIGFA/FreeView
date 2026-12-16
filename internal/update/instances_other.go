//go:build !windows

package update

func OtherInstancesRunning(string) bool { return false }
