package release

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func publish(t *testing.T, version string, change func(files map[string][]byte)) {
	t.Helper()
	public, private, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKIXPublicKey(public)
	if err != nil {
		t.Fatal(err)
	}
	var archive bytes.Buffer
	zipped := gzip.NewWriter(&archive)
	files := tar.NewWriter(zipped)
	for _, name := range []string{"icon.svg", App, CLI} {
		files.WriteHeader(&tar.Header{Name: name, Typeflag: tar.TypeReg, Mode: 0644, Size: int64(len(name))})
		files.Write([]byte(name))
	}
	files.Close()
	zipped.Close()
	name := fmt.Sprintf("uclip-%s-linux-%s.tar.gz", version, runtime.GOARCH)
	checksums := fmt.Appendf(nil, "%x  uclip-%s-linux-other.tar.gz\n%x  %s\n", sha256.Sum256(nil), version, sha256.Sum256(archive.Bytes()), name)
	assets := map[string][]byte{
		"/latest/download/SHA256SUMS":              checksums,
		"/download/" + version + "/SHA256SUMS.sig": ed25519.Sign(private, checksums),
		"/download/" + version + "/" + name:        archive.Bytes(),
	}
	change(assets)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, ok := assets[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Write(body)
	}))
	t.Cleanup(server.Close)
	oldURL, oldKey := URL, SigningKey
	t.Cleanup(func() { URL, SigningKey = oldURL, oldKey })
	URL, SigningKey = server.URL, base64.StdEncoding.EncodeToString(der)
}

func TestSignedReleaseInstallsBothPrograms(t *testing.T) {
	publish(t, "v0.10.0", func(map[string][]byte) {})
	latest, err := Latest(t.Context())
	if err != nil || latest.Version != "v0.10.0" {
		t.Fatalf("latest: %+v, %v", latest, err)
	}
	dir := t.TempDir()
	if err := latest.Download(t.Context(), dir); err != nil {
		t.Fatal(err)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 2 {
		t.Fatalf("extracted %v", entries)
	}
	for _, name := range []string{CLI, App} {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || string(data) != name {
			t.Fatalf("%s: %q, %v", name, data, err)
		}
	}
}

func TestUntrustedReleaseIsRefused(t *testing.T) {
	for name, change := range map[string]func(map[string][]byte){
		"relabelled as newer": func(files map[string][]byte) {
			path := "/latest/download/SHA256SUMS"
			files[path] = bytes.ReplaceAll(files[path], []byte("v0.10.0"), []byte("v0.99.0"))
			files["/download/v0.99.0/SHA256SUMS.sig"] = files["/download/v0.10.0/SHA256SUMS.sig"]
		},
		"missing signature": func(files map[string][]byte) {
			delete(files, "/download/v0.10.0/SHA256SUMS.sig")
		},
		"altered archive": func(files map[string][]byte) {
			for path := range files {
				if strings.HasSuffix(path, ".tar.gz") {
					files[path] = append(files[path], 0)
				}
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			publish(t, "v0.10.0", change)
			dir := t.TempDir()
			latest, err := Latest(t.Context())
			if err == nil {
				err = latest.Download(t.Context(), dir)
			}
			if err == nil {
				t.Fatal("accepted")
			}
			if entries, _ := os.ReadDir(dir); len(entries) != 0 {
				t.Fatalf("extracted %v", entries)
			}
		})
	}
}

func TestInstallerTrustsTheSameKey(t *testing.T) {
	script, err := os.ReadFile("../../website/public/install.sh")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(script), "\nsigning_key="+SigningKey+"\n") {
		t.Fatal("install.sh and uclip upgrade trust different signing keys")
	}
}
