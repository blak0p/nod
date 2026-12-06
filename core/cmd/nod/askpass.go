package main

import (
	"bufio"
	"errors"
	"fmt"
	"net"
	"os"
	"strings"
	"time"
)

// askpass implements `nod askpass <socket>`, the SUDO_ASKPASS helper. It
// prints the password the running `nod exec` serves on socket, or fails.
func askpass(args []string) int {
	if len(args) < 1 {
		fmt.Fprintln(os.Stderr, "nod askpass: missing socket path")
		return 1
	}
	pw, err := fetchPassword(args[0])
	if err != nil {
		fmt.Fprintln(os.Stderr, "nod askpass:", err)
		return 1
	}
	fmt.Fprintln(os.Stdout, pw)
	return 0
}

func fetchPassword(sock string) (string, error) {
	conn, err := net.DialTimeout("unix", sock, 5*time.Second)
	if err != nil {
		return "", errors.New("no nod exec is serving a password")
	}
	defer conn.Close()
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	line, err := bufio.NewReader(conn).ReadString('\n')
	pw := strings.TrimSuffix(line, "\n")
	if err != nil || pw == "" {
		return "", errors.New("password already used or unavailable")
	}
	return pw, nil
}
