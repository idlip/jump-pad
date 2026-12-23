package main

import (
	"context"
	"flag"
	"net"
	"net/http"
	"testing"
	"time"

	"jump-pad/internal/config"
)

func TestServeStopsCleanly(t *testing.T) {
	stopSignal, stop := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- serve(stopSignal, newHTTPServer("127.0.0.1:0", http.NotFoundHandler())) }()

	stop()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("serve = %v, want nil so systemd sees exit status 0", err)
		}
	case <-time.After(shutdownGrace):
		t.Fatal("serve did not return after the stop signal")
	}
}

func TestServeReportsAListenFailure(t *testing.T) {
	taken, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer taken.Close()

	err = serve(context.Background(), newHTTPServer(taken.Addr().String(), http.NotFoundHandler()))
	if err == nil {
		t.Fatal("serve on a taken port = nil, want an error")
	}
}

func TestNewHTTPServerSetsTimeouts(t *testing.T) {
	server := newHTTPServer(":0", http.NotFoundHandler())
	if server.ReadHeaderTimeout == 0 || server.ReadTimeout == 0 || server.IdleTimeout == 0 {
		t.Fatalf("timeouts = %v, %v, %v, want all set", server.ReadHeaderTimeout, server.ReadTimeout, server.IdleTimeout)
	}
}

func TestEveryConfigurationKeyHasAFlag(t *testing.T) {
	flags := registerFlags(flag.NewFlagSet("test", flag.ContinueOnError))
	for _, key := range config.Keys {
		if flags[key] == nil {
			t.Errorf("configuration key %s has no command line flag", key)
		}
	}
	if len(flags) != len(config.Keys) {
		t.Errorf("%d flags for %d keys, want one flag per key", len(flags), len(config.Keys))
	}
}
