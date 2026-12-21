package repository

import "testing"

func TestUUIDOrEmpty(t *testing.T) {
	for _, tt := range []struct {
		name  string
		input string
		want  string
	}{
		{name: "valid uuid", input: "11111111-1111-1111-1111-111111111111", want: "11111111-1111-1111-1111-111111111111"},
		{name: "surrounding spaces", input: " 11111111-1111-1111-1111-111111111111 ", want: "11111111-1111-1111-1111-111111111111"},
		{name: "login is not a uuid", input: "demo", want: ""},
		{name: "empty", input: "", want: ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := uuidOrEmpty(tt.input); got != tt.want {
				t.Fatalf("expected %q, got %q", tt.want, got)
			}
		})
	}
}

func TestIPOrEmpty(t *testing.T) {
	for _, tt := range []struct {
		name  string
		input string
		want  string
	}{
		{name: "bare ipv4", input: "127.0.0.1", want: "127.0.0.1"},
		{name: "remote addr", input: "127.0.0.1:54321", want: "127.0.0.1"},
		{name: "ipv6 remote addr", input: "[::1]:54321", want: "::1"},
		{name: "zone", input: "fe80::1%eth0", want: "fe80::1"},
		{name: "unparsable", input: "not-an-ip", want: ""},
		{name: "empty", input: "", want: ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := ipOrEmpty(tt.input); got != tt.want {
				t.Fatalf("expected %q, got %q", tt.want, got)
			}
		})
	}
}
