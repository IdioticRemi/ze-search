package main

import (
	"fmt"
	"net"
	"net/http"
	"os"
	"time"
)

// healthcheck probes this process's own /healthz over loopback, for
// container health checks (the distroless image has no shell or curl):
//
//	healthcheck: { test: ["/ze-search", "healthcheck"] }
func healthcheck() int {
	listen := os.Getenv("ZE_LISTEN")
	if listen == "" {
		listen = ":8080"
	}
	_, port, err := net.SplitHostPort(listen)
	if err != nil {
		fmt.Fprintln(os.Stderr, "healthcheck: bad ZE_LISTEN:", err)
		return 1
	}
	// Loopback only; this never reaches untrusted hosts.
	c := &http.Client{Timeout: 3 * time.Second}
	res, err := c.Get("http://" + net.JoinHostPort("127.0.0.1", port) + "/healthz")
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
