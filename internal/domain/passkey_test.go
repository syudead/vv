package domain

import (
	"errors"
	"strings"
	"testing"
)

func TestNewPasskeySite(t *testing.T) {
	for _, tc := range []struct {
		https bool
		host  string
		want  PasskeySite
	}{
		{true, "VV.example.com", PasskeySite{"vv.example.com", "https://vv.example.com"}},
		{true, "vv.example.com:8443", PasskeySite{"vv.example.com", "https://vv.example.com:8443"}},
		{false, "localhost:8080", PasskeySite{"localhost", "http://localhost:8080"}},
		{false, "vv.localhost", PasskeySite{"vv.localhost", "http://vv.localhost"}},
		{false, "vv.example.com", PasskeySite{}},
		{true, "nas", PasskeySite{}},
		{true, "192.168.1.20:8443", PasskeySite{}},
		{false, "127.0.0.1:8080", PasskeySite{}},
		{true, "[::1]:8443", PasskeySite{}},
		{true, "[::1]", PasskeySite{}},
		{true, "", PasskeySite{}},
	} {
		got, err := NewPasskeySite(tc.https, tc.host)
		if got != tc.want || errors.Is(err, ErrPasskeySite) != (tc.want == PasskeySite{}) {
			t.Errorf("NewPasskeySite(%v, %q) = %+v, %v", tc.https, tc.host, got, err)
		}
	}
}

func TestNormalizePasskeyName(t *testing.T) {
	longest := strings.Repeat("あ", PasskeyNameMaxLength)
	for input, want := range map[string]string{
		"  Phone ": "Phone", longest: longest, longest + "あ": "", " ": "", "a\tb": "", "a\xff": "",
	} {
		got, err := NormalizePasskeyName(input)
		if got != want || errors.Is(err, ErrInvalidPasskeyName) != (want == "") {
			t.Errorf("NormalizePasskeyName(%q) = %q, %v", input, got, err)
		}
	}
}
