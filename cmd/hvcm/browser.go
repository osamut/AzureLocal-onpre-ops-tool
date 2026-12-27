package main

import (
	"net"
	"os/exec"
	"runtime"
)

// browserURL is the address to open on this PC for the listen address; the token is included when used.
func browserURL(addr, token string) string {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return ""
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	u := "http://" + net.JoinHostPort(host, port) + "/"
	if token != "" {
		u += "?token=" + token
	}
	return u
}

// openBrowser opens the default browser. Only Windows is supported; elsewhere the printed URL is used.
func openBrowser(u string) error {
	if runtime.GOOS != "windows" || u == "" {
		return nil
	}
	return exec.Command("rundll32", "url.dll,FileProtocolHandler", u).Start()
}
