package release

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
)

var (
	URL        = "https://github.com/narasaka/universal-clipboard/releases"
	SigningKey = "MCowBQYDK2VwAyEA5ci7jHN6EgE52GS41rrn0mtNmwzpLoAoj0+TErSXO6g="
)

const (
	checksumsName  = "SHA256SUMS"
	signatureName  = checksumsName + ".sig"
	maxChecksums   = 64 << 10
	maxArchive     = 256 << 20
	maxProgramSize = 512 << 20
)

const (
	CLI = "uclip"
	App = "uclip-gui"
)

var archiveLine = regexp.MustCompile(`^([0-9a-f]{64})  (uclip-(v\d+\.\d+\.\d+)-linux-` + runtime.GOARCH + `\.tar\.gz)$`)

type Release struct {
	Version string
	archive string
	sum     string
}

func Latest(ctx context.Context) (Release, error) {
	checksums, err := fetch(ctx, URL+"/latest/download/"+checksumsName, maxChecksums)
	if err != nil {
		return Release{}, err
	}
	latest, err := parse(checksums)
	if err != nil {
		return Release{}, err
	}
	signature, err := fetch(ctx, latest.asset(signatureName), maxChecksums)
	if err != nil {
		return Release{}, err
	}
	if err := verify(checksums, signature); err != nil {
		return Release{}, err
	}
	return latest, nil
}

func (r Release) Download(ctx context.Context, dir string) error {
	archive, err := fetch(ctx, r.asset(r.archive), maxArchive)
	if err != nil {
		return err
	}
	if sum := sha256.Sum256(archive); hex.EncodeToString(sum[:]) != r.sum {
		return fmt.Errorf("%s does not match its signed checksum", r.archive)
	}
	return extract(archive, dir)
}

func (r Release) asset(name string) string {
	return URL + "/download/" + r.Version + "/" + name
}

func parse(checksums []byte) (Release, error) {
	for line := range strings.Lines(string(checksums)) {
		if match := archiveLine.FindStringSubmatch(strings.TrimSuffix(line, "\n")); match != nil {
			return Release{Version: match[3], archive: match[2], sum: match[1]}, nil
		}
	}
	return Release{}, fmt.Errorf("the latest release has no Linux %s build", runtime.GOARCH)
}

func verify(message, signature []byte) error {
	der, err := base64.StdEncoding.DecodeString(SigningKey)
	if err != nil {
		return err
	}
	parsed, err := x509.ParsePKIXPublicKey(der)
	if err != nil {
		return err
	}
	key, ok := parsed.(ed25519.PublicKey)
	if !ok || !ed25519.Verify(key, message, signature) {
		return errors.New("the release signature is not valid")
	}
	return nil
}

func fetch(ctx context.Context, url string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("download %s: %s", url, resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, fmt.Errorf("download %s: %w", url, err)
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("download %s: larger than %d bytes", url, limit)
	}
	return data, nil
}

func extract(archive []byte, dir string) error {
	unzipped, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return err
	}
	missing := []string{CLI, App}
	for files := tar.NewReader(unzipped); len(missing) > 0; {
		file, err := files.Next()
		if err == io.EOF {
			return fmt.Errorf("the release archive is missing %s", strings.Join(missing, " and "))
		}
		if err != nil {
			return err
		}
		index := slices.Index(missing, file.Name)
		if index < 0 || file.Typeflag != tar.TypeReg {
			continue
		}
		if err := writeProgram(filepath.Join(dir, file.Name), files); err != nil {
			return err
		}
		missing = slices.Delete(missing, index, index+1)
	}
	return nil
}

func writeProgram(path string, content io.Reader) error {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0755)
	if err != nil {
		return err
	}
	written, err := io.Copy(file, io.LimitReader(content, maxProgramSize+1))
	if err == nil && written > maxProgramSize {
		err = fmt.Errorf("%s is larger than %d bytes", path, maxProgramSize)
	}
	if err == nil {
		err = file.Sync()
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	return err
}
