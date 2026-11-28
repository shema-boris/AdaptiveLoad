package config

import (
	"strings"
	"testing"
)

func TestDecode(t *testing.T) {
	const valid = "listen: '127.0.0.1:8080'\nbackends: ['http://localhost:8081/', 'https://[::1]:8443']\n"
	cfg, err := decode(strings.NewReader(valid))
	if err != nil || cfg.Listen != "127.0.0.1:8080" || len(cfg.Backends) != 2 {
		t.Fatalf("decode valid config: %+v, %v", cfg, err)
	}
	for _, input := range []string{
		"", "listen: ':8080'\nbackends: []", valid + "unknown: true\n",
		valid + "---\n{}", valid + "listen: ':8080'\n",
	} {
		if _, err := decode(strings.NewReader(input)); err == nil {
			t.Errorf("accepted invalid YAML %q", input)
		}
	}
}

func TestValidateListen(t *testing.T) {
	for _, addr := range []string{":8080", "localhost:80", "[::1]:65535"} {
		if err := ValidateListen(addr); err != nil {
			t.Errorf("rejected %s: %v", addr, err)
		}
	}
	for _, addr := range []string{"", "localhost", ":http", ":0", ":65536", ":+12", "[localhost]:80", "bad_host:80", "http://localhost:80", "[]:80"} {
		if err := ValidateListen(addr); err == nil {
			t.Errorf("accepted invalid listener %q", addr)
		}
	}
}
