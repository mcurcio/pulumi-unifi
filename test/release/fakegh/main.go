// fakegh serves one GitHub release over TLS the way api.github.com does for
// Pulumi's github:// plugin source (sdk/go/common/workspace/plugins.go,
// githubSource.downloadViaAPI): GET /repos/<owner>/<repo>/releases/tags/v<V>
// lists the assets by name and API url, and GET on an asset's url with
// Accept: application/octet-stream returns its bytes. Every file in -assets
// is an asset. It makes its own CA and a certificate for -host, and writes
// the CA to -ca for the client to trust (SSL_CERT_FILE). Every request is
// logged to stdout, so the caller can check what the client asked for.
package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"flag"
	"fmt"
	"log"
	"math/big"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

type asset struct {
	ID                 int    `json:"id"`
	Name               string `json:"name"`
	URL                string `json:"url"`
	BrowserDownloadURL string `json:"browser_download_url"`
	Size               int64  `json:"size"`
}

func main() {
	var host, owner, repo, version, assets, caOut, addr string
	flag.StringVar(&host, "host", "api.github.com", "the API host the client is told to use")
	flag.StringVar(&owner, "owner", "", "repository owner")
	flag.StringVar(&repo, "repo", "", "repository name")
	flag.StringVar(&version, "version", "", "the release's version (its tag is v<version>)")
	flag.StringVar(&assets, "assets", "", "directory whose files are the release's assets")
	flag.StringVar(&caOut, "ca", "", "where to write the CA certificate (PEM)")
	flag.StringVar(&addr, "addr", ":443", "listen address")
	flag.Parse()
	if owner == "" || repo == "" || version == "" || assets == "" || caOut == "" {
		flag.Usage()
		os.Exit(2)
	}
	entries, err := os.ReadDir(assets)
	if err != nil {
		log.Fatal(err)
	}
	var list []asset
	files := map[int]string{}
	names := []string{}
	for _, e := range entries {
		if e.Type().IsRegular() {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	base := fmt.Sprintf("https://%s/repos/%s/%s", host, owner, repo)
	for i, n := range names {
		fi, err := os.Stat(filepath.Join(assets, n))
		if err != nil {
			log.Fatal(err)
		}
		id := i + 1
		files[id] = filepath.Join(assets, n)
		list = append(list, asset{ID: id, Name: n, URL: base + "/releases/assets/" + strconv.Itoa(id),
			BrowserDownloadURL: fmt.Sprintf("https://github.com/%s/%s/releases/download/v%s/%s", owner, repo, version, n), Size: fi.Size()})
	}
	release := map[string]any{"tag_name": "v" + version, "draft": false, "prerelease": false, "assets": list}

	cert, err := certificate(host, caOut)
	if err != nil {
		log.Fatal(err)
	}
	prefix := "/repos/" + owner + "/" + repo + "/releases/"
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		code := serve(w, r, prefix, version, release, files)
		fmt.Printf("%s %s accept=%q -> %d\n", r.Method, r.URL.Path, r.Header.Get("Accept"), code)
	})
	srv := &http.Server{Addr: addr, Handler: mux, ReadHeaderTimeout: 10 * time.Second,
		TLSConfig: &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}}
	fmt.Printf("serving v%s of %s/%s (%d assets) as https://%s\n", version, owner, repo, len(list), host)
	log.Fatal(srv.ListenAndServeTLS("", ""))
}

func serve(w http.ResponseWriter, r *http.Request, prefix, version string, release map[string]any, files map[int]string) int {
	p := r.URL.Path
	switch {
	case r.Method != http.MethodGet:
	case p == prefix+"tags/v"+version || p == prefix+"latest":
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(release)
		return http.StatusOK
	case strings.HasPrefix(p, prefix+"assets/"):
		id, err := strconv.Atoi(strings.TrimPrefix(p, prefix+"assets/"))
		f, ok := files[id]
		if err != nil || !ok {
			break
		}
		// The API returns the asset's JSON unless asked for its bytes.
		if r.Header.Get("Accept") != "application/octet-stream" {
			http.Error(w, "asset bytes need Accept: application/octet-stream", http.StatusUnsupportedMediaType)
			return http.StatusUnsupportedMediaType
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		http.ServeFile(w, r, f)
		return http.StatusOK
	}
	http.NotFound(w, r)
	return http.StatusNotFound
}

// certificate makes a throwaway CA, writes it to caOut, and returns a
// certificate for host signed by it.
func certificate(host, caOut string) (tls.Certificate, error) {
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, err
	}
	now := time.Now()
	caTmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "release dry-run CA"},
		NotBefore: now.Add(-time.Hour), NotAfter: now.Add(24 * time.Hour), IsCA: true, BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature}
	caDER, err := x509.CreateCertificate(rand.Reader, caTmpl, caTmpl, &caKey.PublicKey, caKey)
	if err != nil {
		return tls.Certificate{}, err
	}
	ca, err := x509.ParseCertificate(caDER)
	if err != nil {
		return tls.Certificate{}, err
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, err
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: host}, DNSNames: []string{host},
		NotBefore: now.Add(-time.Hour), NotAfter: now.Add(24 * time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, ca, &key.PublicKey, caKey)
	if err != nil {
		return tls.Certificate{}, err
	}
	tmp := caOut + ".tmp"
	if err := os.WriteFile(tmp, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER}), 0o644); err != nil {
		return tls.Certificate{}, err
	}
	if err := os.Rename(tmp, caOut); err != nil {
		return tls.Certificate{}, err
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, nil
}
