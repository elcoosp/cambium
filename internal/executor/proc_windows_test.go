//go:build windows

package executor

func processSignalsSupported() bool { return false }

func processAlive(int) bool { return false }
