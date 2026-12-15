package daemon

import "testing"

func TestLocalOriginAddress(t *testing.T) {
	for _, tc := range []struct {
		service, want string
		invalid       bool
	}{
		{"http://127.0.0.1:8080", "127.0.0.1:8080", false},
		{"https://[::1]", "[::1]:443", false},
		{"http://127.0.0.2", "127.0.0.2:80", false},
		{"https://backend.internal:9443", "", false},
		{"http://192.0.2.50:8080", "", false},
		{"https://[2001:db8::aa]:9443", "", false},
		{"ftp://invalid.example.test", "", true},
	} {
		got, err := localOriginAddress(tc.service)
		if (err != nil) != tc.invalid || got != tc.want {
			t.Errorf("localOriginAddress(%q) = (%q, %v); want (%q, invalid=%t)", tc.service, got, err, tc.want, tc.invalid)
		}
	}
}
