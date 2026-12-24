//go:build !linux

package main

func attach(Leaf) bool { return false }
