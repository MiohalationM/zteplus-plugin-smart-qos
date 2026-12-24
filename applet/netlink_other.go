//go:build !linux

package applet

func attach(Leaf) bool { return false }
