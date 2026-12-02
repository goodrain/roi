package packages

import (
	"context"
	"net"
	"net/http"
	"testing"
)

func TestCNBDownloadsRejectPrivateOrCredentialDestinations(t *testing.T) {
	for _, raw := range []string{"http://example.invalid/archive", "https://127.0.0.1/archive", "https://[::1]/archive", "https://169.254.169.254/archive", "https://10.0.0.1/archive", "https://100.64.0.1/archive", "https://user:pass@example.invalid/archive", "https://example.invalid/archive#fragment"} {
		if err := validateCNBDownloadURL(raw); err == nil {
			t.Fatalf("unsafe URL accepted: %s", raw)
		}
	}
	for _, raw := range []string{"https://github.com/goodrain/rainbond/releases/download/v1/asset", "https://release-assets.githubusercontent.com/archive?signature=example"} {
		if err := validateCNBDownloadURL(raw); err != nil {
			t.Fatal(err)
		}
	}
}

func TestCNBDownloadsRejectMixedPublicPrivateDNSBeforeDial(t *testing.T) {
	dialed := false
	resolve := func(context.Context, string) ([]net.IPAddr, error) {
		return []net.IPAddr{{IP: net.ParseIP("1.1.1.1")}, {IP: net.ParseIP("127.0.0.1")}}, nil
	}
	dial := func(context.Context, string, string) (net.Conn, error) { dialed = true; return nil, nil }
	if _, err := dialCNBPublic(context.Background(), "tcp", "example.invalid:443", resolve, dial); err == nil {
		t.Fatal("private DNS answer accepted")
	}
	if dialed {
		t.Fatal("request dialed before validating all DNS addresses")
	}
}

func TestCNBClientRedirectRechecksHTTPSAndDisablesProxyCredentials(t *testing.T) {
	client := newCNBHTTPClient(0)
	if client.Transport.(*http.Transport).Proxy != nil {
		t.Fatal("CNB download inherits ambient proxy configuration")
	}
	request, _ := http.NewRequest("GET", "http://example.invalid/redirect", nil)
	if err := client.CheckRedirect(request, []*http.Request{{}}); err == nil {
		t.Fatal("HTTP redirect accepted")
	}
	request, _ = http.NewRequest("GET", "https://127.0.0.1/private", nil)
	if err := client.CheckRedirect(request, []*http.Request{{}}); err == nil {
		t.Fatal("private redirect accepted")
	}
}
