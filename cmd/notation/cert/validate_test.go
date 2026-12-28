// Copyright The Notary Project Authors.
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
// http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package cert

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/notaryproject/notation-go/dir"
)

func writeSelfSignedPEM(t *testing.T, path string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "notation-test"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	block := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	if err := os.WriteFile(path, block, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestCertShowAndDeleteRejectPathTraversal(t *testing.T) {
	tmp := t.TempDir()
	origUserConfigDir := dir.UserConfigDir
	dir.UserConfigDir = tmp
	t.Cleanup(func() { dir.UserConfigDir = origUserConfigDir })

	otherCert := filepath.Join(tmp, "truststore", "x509", "ca", "other", "keep.crt")
	storeDir := filepath.Join(tmp, "truststore", "x509", "ca", "mine")
	writeSelfSignedPEM(t, otherCert)
	if err := os.MkdirAll(storeDir, 0o700); err != nil {
		t.Fatal(err)
	}

	cases := []string{"../other/keep.crt", "sub/keep.crt", `..\other\keep.crt`, ".", ".."}
	for _, tc := range cases {
		t.Run("show/"+tc, func(t *testing.T) {
			err := showCerts(context.Background(), &certShowOpts{
				storeType:  "ca",
				namedStore: "mine",
				cert:       tc,
			})
			if err == nil || !strings.Contains(err.Error(), "invalid certificate file name") {
				t.Fatalf("showCerts(%q) = %v, expected invalid certificate file name error", tc, err)
			}
		})
		t.Run("delete/"+tc, func(t *testing.T) {
			err := deleteCerts(&certDeleteOpts{
				storeType:  "ca",
				namedStore: "mine",
				cert:       tc,
				confirmed:  true,
			})
			if err == nil || !strings.Contains(err.Error(), "invalid certificate file name") {
				t.Fatalf("deleteCerts(%q) = %v, expected invalid certificate file name error", tc, err)
			}
		})
	}
	// Valid certificate file name in the target named store still works.
	mineCert := filepath.Join(storeDir, "valid.crt")
	writeSelfSignedPEM(t, mineCert)
	if err := showCerts(context.Background(), &certShowOpts{
		storeType: "ca", namedStore: "mine", cert: "valid.crt",
	}); err != nil {
		t.Fatalf("showCerts(valid.crt) failed: %v", err)
	}
	if err := deleteCerts(&certDeleteOpts{
		storeType: "ca", namedStore: "mine", cert: "valid.crt", confirmed: true,
	}); err != nil {
		t.Fatalf("deleteCerts(valid.crt) failed: %v", err)
	}
	if _, err := os.Stat(otherCert); err != nil {
		t.Fatalf("certificate in another named store was removed: %v", err)
	}
}
