package backend

import "testing"

func TestParse(t *testing.T) {
	for _, raw := range []string{"http://localhost", "https://example.com:443/", "http://[::1]:8080", "http://[::1]"} {
		if _, err := Parse(raw); err != nil {
			t.Errorf("rejected %s: %v", raw, err)
		}
	}
	for _, raw := range []string{
		"localhost:8080", "ftp://example.org", "http:///example.org", "http://user@host",
		"http://host:", "http://host:0", "http://host:65536", "http://host:abc", "http://-host",
		"http://host/path", "http://host?", "http://host?q=x", "http://host#", "http://host#fragment",
		"http://[host]", "http://[fe80::1%25Ethernet]", "http://2001:db8::1",
	} {
		if _, err := Parse(raw); err == nil {
			t.Errorf("accepted invalid origin %q", raw)
		}
	}
}
