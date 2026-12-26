//go:build !windows

package main

import "fmt"

func printToWindows(printRequest, func(done, total int)) (bool, error) {
	return false, fmt.Errorf("printing is available on Windows only")
}
