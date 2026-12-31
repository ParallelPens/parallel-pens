// Command package builds offline distributions. It never publishes a release.
// Supply an Ed25519 PKCS#8 PEM on stdin or choose a disposable local test key.
package main

import (
	"archive/zip"
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
)

func key(local bool) (ed25519.PrivateKey, error) {
	if local {
		_, priv, err := ed25519.GenerateKey(nil)
		return priv, err
	}
	data, err := io.ReadAll(io.LimitReader(os.Stdin, 4096))
	if err != nil {
		return nil, err
	}
	block, rest := pem.Decode(data)
	if block == nil || block.Type != "PRIVATE KEY" || len(bytes.TrimSpace(rest)) != 0 {
		return nil, errors.New("provide a PKCS#8 Ed25519 signing key on stdin or use -local for testing")
	}
	k, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	priv, ok := k.(ed25519.PrivateKey)
	if err != nil || !ok {
		return nil, errors.New("invalid Ed25519 signing key")
	}
	return priv, nil
}

var documents = []string{"LICENSE", "README.md", "docs/go-guide.md", "docs/go-verification.md", "docs/START-HERE.txt"}

const repository = "https://github.com/ParallelPens/parallel-pens/blob/main/"

// A Markdown link, or an image in HTML. The target is the middle group.
var link = regexp.MustCompile(`(\]\(|\b(?:src|srcset|href)=")([^)"\s]+)([)"])`)
var absolute = regexp.MustCompile(`^(?:[a-z][a-z0-9+.-]*:|#)`)

// The archive holds only a few documents. Point links to anything else at the
// repository, and stop if a target does not exist there either.
func repositoryLinks(file string, data []byte) ([]byte, error) {
	var broken error
	out := link.ReplaceAllFunc(data, func(match []byte) []byte {
		m := link.FindSubmatch(match)
		target, anchor, _ := strings.Cut(string(m[2]), "#")
		if absolute.Match(m[2]) {
			return match
		}
		// Archive and link paths use forward slashes on every platform.
		target = path.Join(path.Dir(file), target)
		if slices.Contains(documents, target) {
			return match
		}
		if _, err := os.Stat(filepath.FromSlash(target)); err != nil || strings.HasPrefix(target, "..") {
			broken = errors.Join(broken, fmt.Errorf("%s links to missing %s", file, target))
			return match
		}
		url := repository + target
		switch path.Ext(target) {
		case ".png", ".webp", ".svg":
			url += "?raw=true"
		}
		if anchor != "" {
			url += "#" + anchor
		}
		return []byte(string(m[1]) + url + string(m[3]))
	})
	return out, broken
}

func bundle(name string, binary, sig []byte) ([]byte, error) {
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	add := func(filename string, data []byte, mode os.FileMode) error {
		h := &zip.FileHeader{Name: filename, Method: zip.Deflate}
		h.SetMode(mode)
		w, err := z.CreateHeader(h)
		if err == nil {
			_, err = w.Write(data)
		}
		return err
	}
	if err := add(name, binary, 0755); err != nil {
		return nil, err
	}
	if err := add(name+".sig", sig, 0644); err != nil {
		return nil, err
	}
	for _, path := range documents {
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		if strings.HasSuffix(path, ".md") {
			if data, err = repositoryLinks(path, data); err != nil {
				return nil, err
			}
		}
		if path == "docs/START-HERE.txt" {
			path = "START-HERE.txt"
		}
		if err = add(path, data, 0644); err != nil {
			return nil, err
		}
	}
	if err := z.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func targets(native bool) []string {
	if native {
		return []string{runtime.GOOS + "-" + runtime.GOARCH}
	}
	return []string{"darwin-arm64", "darwin-amd64", "linux-arm64", "linux-amd64", "windows-arm64", "windows-amd64"}
}

func build(out string, priv ed25519.PrivateKey, local, native bool) error {
	if err := os.Mkdir(out, 0755); err != nil {
		return err
	}
	pub := priv.Public().(ed25519.PublicKey)
	public := "public-key"
	if local {
		public = "LOCAL-TEST-KEY"
	}
	der, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		return err
	}
	if err = os.WriteFile(filepath.Join(out, public+".pem"), pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}), 0644); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(out, public+".hex"), []byte(fmt.Sprintf("%x\n", []byte(pub))), 0644); err != nil {
		return err
	}
	var sums bytes.Buffer
	for _, pair := range targets(native) {
		platform, arch, _ := strings.Cut(pair, "-")
		target := "parallel-pens-" + platform + "-" + arch
		dir := filepath.Join(out, target)
		if err := os.Mkdir(dir, 0755); err != nil {
			return err
		}
		name := "parallel-pens"
		if platform == "windows" {
			name += ".exe"
		}
		path := filepath.Join(dir, name)
		cmd := exec.Command("go", "build", "-buildvcs=false", "-trimpath", "-ldflags=-s -w", "-o", path, ".")
		cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS="+platform, "GOARCH="+arch)
		cmd.Stderr = os.Stderr
		if err := cmd.Run(); err != nil {
			return err
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		sig := ed25519.Sign(priv, b)
		if !ed25519.Verify(pub, b, sig) {
			return errors.New("signature verification failed")
		}
		if err = os.WriteFile(path+".sig", sig, 0644); err != nil {
			return err
		}
		archive, err := bundle(name, b, sig)
		if err != nil {
			return err
		}
		if err = os.WriteFile(filepath.Join(out, target+".zip"), archive, 0644); err != nil {
			return err
		}
		fmt.Fprintf(&sums, "%x  %s.zip\n", sha256.Sum256(archive), target)
		fmt.Println(target)
	}
	if err := os.WriteFile(filepath.Join(out, "SHA256SUMS"), sums.Bytes(), 0644); err != nil {
		return err
	}
	if err = os.WriteFile(filepath.Join(out, "SHA256SUMS.sig"), ed25519.Sign(priv, sums.Bytes()), 0644); err != nil {
		return err
	}
	return verify(out, pub, native, "")
}

func main() {
	local := flag.Bool("local", false, "use a disposable key for local verification only")
	out := flag.String("out", "dist", "distribution directory")
	native := flag.Bool("native", false, "build or verify only this platform")
	check := flag.String("check", "", "verify an existing distribution with the trusted hex public key")
	extract := flag.String("extract", "", "write the verified native binary to a new file (with -check)")
	flag.Parse()
	if flag.NArg() != 0 || (*check != "" && *local) || (*check == "" && *extract != "") {
		log.Fatal("invalid package options")
	}
	if *check != "" {
		pub, err := hex.DecodeString(*check)
		if err != nil || len(pub) != ed25519.PublicKeySize {
			log.Fatal("invalid Ed25519 public key")
		}
		if err := verify(*out, pub, *native, *extract); err != nil {
			log.Fatal(err)
		}
		fmt.Println("Verified signed checksums, archives and executables")
		return
	}
	priv, err := key(*local)
	if err != nil {
		log.Fatal(err)
	}
	if err = build(*out, priv, *local, *native); err != nil {
		log.Fatal(err)
	}
}
