//go:build windows

package layerstore

func crashSignalsSupported() bool { return false }

func killSelf() {}
