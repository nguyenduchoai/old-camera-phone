//go:build !(darwin || linux)

package main

func warnIfDiskSmall(string, int64) {}
