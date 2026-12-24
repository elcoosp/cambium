//go:build unix && !linux

package executor

func ensureSubreaper() {}

func reapGroup(int) {}
