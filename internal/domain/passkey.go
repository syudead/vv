package domain

import (
	"errors"
	"net"
	"net/netip"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

var (
	// ErrPasskeySite marks an address where browsers refuse passkeys: an IP address, a single-label name or plain HTTP.
	ErrPasskeySite        = errors.New("passkeys are not available at this address")
	ErrInvalidPasskeyName = errors.New("invalid passkey name")
	// ErrPasskeyRejected covers an expired, reused or foreign ceremony and a response that does not verify.
	ErrPasskeyRejected = errors.New("the passkey response was rejected")
)

// PasskeyNameMaxLength counts Unicode code points.
const PasskeyNameMaxLength = 100

// PasskeySite is the address a passkey ceremony runs at. A passkey works only at the domain it was registered at.
type PasskeySite struct {
	Domain string
	Origin string
}

// NewPasskeySite derives the site from the request's Host and scheme, following the browsers' rules for passkeys.
func NewPasskeySite(https bool, host string) (PasskeySite, error) {
	host = strings.ToLower(host)
	name := host
	if withoutPort, _, err := net.SplitHostPort(host); err == nil {
		name = withoutPort
	}
	if _, err := netip.ParseAddr(strings.Trim(name, "[]")); err == nil {
		return PasskeySite{}, ErrPasskeySite
	}
	local := name == "localhost" || strings.HasSuffix(name, ".localhost")
	if !local && (!https || !strings.Contains(name, ".")) {
		return PasskeySite{}, ErrPasskeySite
	}
	scheme := "http"
	if https {
		scheme = "https"
	}
	return PasskeySite{Domain: name, Origin: scheme + "://" + host}, nil
}

// PasskeyCredential is what verifying a later sign-in needs; it holds no secret.
type PasskeyCredential struct {
	ID         []byte
	UserHandle []byte
	PublicKey  []byte
	// SignCount stays zero for synced passkeys.
	SignCount      uint32
	BackupEligible bool
}

type Passkey struct {
	ID         int64
	Name       string
	Domain     string
	CreatedAt  time.Time
	LastUsedAt time.Time // Zero until first use.
	Credential PasskeyCredential
}

// NormalizePasskeyName trims surrounding whitespace and accepts 1–100 code points without control characters.
func NormalizePasskeyName(input string) (string, error) {
	name := strings.TrimSpace(input)
	if name == "" || !utf8.ValidString(name) || utf8.RuneCountInString(name) > PasskeyNameMaxLength ||
		strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return "", ErrInvalidPasskeyName
	}
	return name, nil
}
