package main

import (
	"fmt"
	"net"
	"net/http"
	"os"
	"time"
)

// healthcheck probes this process's own /healthz, for container health
// checks (the distroless image has no shell or curl):
//
//	healthcheck: { test: ["/ze-search", "healthcheck"] }
func healthcheck() int {
	listen := os.Getenv("ZE_LISTEN")
	if listen == "" {
		listen = ":8080"
	}
	addr, err := probeAddr(listen)
	if err != nil {
		fmt.Fprintln(os.Stderr, "healthcheck: bad ZE_LISTEN:", err)
		return 1
	}
	// Only ever targets our own listen address; never untrusted hosts.
	c := &http.Client{Timeout: 3 * time.Second}
	res, err := c.Get("http://" + addr + "/healthz")
	if err != nil {
		fmt.Fprintln(os.Stderr, "healthcheck:", err)
		return 1
	}
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		fmt.Fprintln(os.Stderr, "healthcheck: status", res.StatusCode)
		return 1
	}
	return 0
}

// probeAddr turns a listen address into one we can connect to: wildcard
// binds are probed on the matching loopback, explicit hosts as-is.
func probeAddr(listen string) (string, error) {
	host, port, err := net.SplitHostPort(listen)
	if err != nil {
		return "", err
	}
	switch host {
	case "", "0.0.0.0":
		host = "127.0.0.1"
	case "::":
		host = "::1"
	}
	return net.JoinHostPort(host, port), nil
}
