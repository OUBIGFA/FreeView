//go:build !windows

package main

func displayBitmapLimit() int { return defaultMaxDisplayBitmapSide }

func resolveDisplayBitmapLimit(int, int) int { return defaultMaxDisplayBitmapSide }
