//go:build !unix

package main

import (
	"os"

	"golang.org/x/crypto/ssh"
)

func enterRawMode(*os.File) (func(), error) { return func() {}, nil }

func terminalSize(*os.File) (int, int) { return 80, 24 }

func watchWindowResize(*ssh.Session, *os.File) func() { return func() {} }
