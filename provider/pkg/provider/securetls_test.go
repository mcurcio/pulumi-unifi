package provider

import (
	"context"
	"crypto/x509"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	pulumirpc "github.com/pulumi/pulumi/sdk/v3/proto/go"
)

// TestSecureTLSPathTrustsCAviaSSLCertFile is the no-Docker partial of E-M4.3: the
// CA-pinned secure path (allowInsecure=false), which every other integration/wire
// test bypasses with allowInsecure=true. It points SSL_CERT_FILE at the httptest
// server's own certificate and asserts that, with verification ON, the handshake
// succeeds (the one controller client's TLS policy, controller.Transport).
//
// Platform note: Go's default transport honors SSL_CERT_FILE only on Linux. On
// darwin it verifies against the Security.framework keychain and ignores
// SSL_CERT_FILE, so this test skips there (the live keychain-trust path is the
// Tier-2 e2e concern). That verification is on unless allowInsecure is set
// is the controller package's own test.
func TestSecureTLSPathTrustsCAviaSSLCertFile(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skipf("SSL_CERT_FILE CA trust is honored by Go's default transport only on linux; on %s it uses the keychain (Tier-2 e2e)", runtime.GOOS)
	}

	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"count":0,"data":[],"limit":25,"offset":0,"totalCount":0}`))
	}))
	defer srv.Close()

	// Write the server's cert as a PEM trust bundle and point SSL_CERT_FILE at it.
	caPath := filepath.Join(t.TempDir(), "ca.pem")
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})
	if err := os.WriteFile(caPath, certPEM, 0o600); err != nil {
		t.Fatalf("write CA bundle: %v", err)
	}
	t.Setenv("SSL_CERT_FILE", caPath)
	// Reset the cached system cert pool so Go re-reads SSL_CERT_FILE.
	x509.SystemCertPool() //nolint:errcheck // priming/ignoring; SystemCertPool caches per-process

	rp := newPlugin(t)

	// allowInsecure deliberately UNSET → verification stays on, trust comes from
	// the CA bundle.
	if _, err := rp.Configure(context.Background(), &pulumirpc.ConfigureRequest{
		Variables: map[string]string{
			"unifi-native:config:apiKey":  "k",
			"unifi-native:config:apiHost": strings.TrimPrefix(srv.URL, "https://"),
		},
	}); err != nil {
		t.Fatalf("Configure: %v", err)
	}

	// The CA-trusted handshake must succeed with verification on.
	out := invokeDataSource(t, rp, "unifi-native:index:listCountries")
	_ = out // a non-error Invoke is the success signal; body is an empty stub
}
