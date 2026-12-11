package main

import (
	"context"
	"net"
	"testing"
	"time"
)

func TestParseLaunchOptions(t *testing.T) {
	tests := []struct {
		name           string
		args           []string
		wantBackground bool
		wantErr        bool
	}{
		{name: "interactive", args: nil},
		{name: "background flag", args: []string{"--background"}, wantBackground: true},
		{name: "single dash", args: []string{"-background"}, wantBackground: true},
		{name: "unknown flag", args: []string{"--nope"}, wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			opts, err := parseLaunchOptions(tc.args)
			if (err != nil) != tc.wantErr {
				t.Fatalf("parseLaunchOptions(%v) err = %v, wantErr %v", tc.args, err, tc.wantErr)
			}
			if err == nil && opts.Background != tc.wantBackground {
				t.Fatalf("Background = %v, want %v", opts.Background, tc.wantBackground)
			}
		})
	}
}

func TestShouldOpenDashboardOnLaunch(t *testing.T) {
	tests := []struct {
		name     string
		opts     launchOptions
		embedded bool
		want     bool
	}{
		{name: "interactive release build", opts: launchOptions{}, embedded: true, want: true},
		{name: "background release build", opts: launchOptions{Background: true}, embedded: true, want: false},
		{name: "dev build without embedded UI", opts: launchOptions{}, embedded: false, want: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := shouldOpenDashboardOnLaunch(tc.opts, tc.embedded); got != tc.want {
				t.Fatalf("shouldOpenDashboardOnLaunch() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestWaitForServerReady(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen failed: %v", err)
	}
	defer ln.Close()

	if !waitForServerReady(context.Background(), ln.Addr().String(), time.Second) {
		t.Fatalf("expected waitForServerReady to succeed for open listener")
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if waitForServerReady(ctx, ln.Addr().String(), time.Second) {
		t.Fatalf("expected waitForServerReady to return false when context is canceled")
	}
}
