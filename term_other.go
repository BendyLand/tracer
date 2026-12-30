//go:build !(linux || darwin || freebsd || openbsd || netbsd)

package main

import "os"

func termWidth(*os.File) int { return 0 }
