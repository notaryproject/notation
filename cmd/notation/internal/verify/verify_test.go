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

package verify

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/notaryproject/notation-go"
	"github.com/notaryproject/notation-go/dir"
	"github.com/notaryproject/notation-go/registry"
	"github.com/notaryproject/notation-go/verifier/trustpolicy"
	"github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
)

func TestGetVerifier(t *testing.T) {
	defer func(oldConfiDir, oldCacheDir string) {
		dir.UserConfigDir = oldConfiDir
		dir.UserCacheDir = oldCacheDir
	}(dir.UserConfigDir, dir.UserCacheDir)

	t.Run("oci success", func(t *testing.T) {
		tempRoot := t.TempDir()
		dir.UserConfigDir = tempRoot
		path := filepath.Join(tempRoot, "trustpolicy.oci.json")
		policyJson, _ := json.Marshal(dummyOCIPolicyDocument(false))
		if err := os.WriteFile(path, policyJson, 0600); err != nil {
			t.Fatalf("write oci policy file failed. Error: %v", err)
		}
		t.Cleanup(func() { os.RemoveAll(tempRoot) })

		v, err := GetVerifier(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		t.Run("no matching scope", func(t *testing.T) {
			err := v.validateTrustStores(t.Context(), "example.com/other@"+digest.FromString("artifact").String())
			if !errors.As(err, &notation.NoApplicableTrustPolicyError{}) {
				t.Fatalf("expected no applicable policy, got %v", err)
			}
		})
	})

	t.Run("non-existing oci trust policy", func(t *testing.T) {
		dir.UserConfigDir = "/"
		expectedErrMsg := "trust policy is not present. To create a trust policy, see: https://notaryproject.dev/docs/quickstart/#create-a-trust-policy"
		_, err := GetVerifier(context.Background())
		if err == nil || err.Error() != expectedErrMsg {
			t.Fatalf("expected %s, but got %s", expectedErrMsg, err)
		}
	})

	t.Run("invalid oci trust policy", func(t *testing.T) {
		tempRoot := t.TempDir()
		dir.UserConfigDir = tempRoot
		path := filepath.Join(tempRoot, "trustpolicy.oci.json")
		policyJson, _ := json.Marshal(dummyOCIPolicyDocument(true))
		if err := os.WriteFile(path, policyJson, 0600); err != nil {
			t.Fatalf("write oci policy file failed. Error: %v", err)
		}
		t.Cleanup(func() { os.RemoveAll(tempRoot) })

		expectedErrMsg := "oci trust policy document has empty version, version must be specified"
		_, err := GetVerifier(context.Background())
		if err == nil || err.Error() != expectedErrMsg {
			t.Fatalf("expected %s, but got %s", expectedErrMsg, err)
		}
	})
}

type unsignedRepository struct {
	registry.Repository
	listed bool
}

func (r *unsignedRepository) Resolve(_ context.Context, ref string) (ocispec.Descriptor, error) {
	return ocispec.Descriptor{Digest: digest.Digest(ref)}, nil
}

func (r *unsignedRepository) ListSignatures(context.Context, ocispec.Descriptor, func([]ocispec.Descriptor) error) error {
	r.listed = true
	return nil
}

func setupTrustStores(t *testing.T) {
	t.Helper()
	oldConfig, oldCache := dir.UserConfigDir, dir.UserCacheDir
	t.Cleanup(func() { dir.UserConfigDir, dir.UserCacheDir = oldConfig, oldCache })
	dir.UserConfigDir, dir.UserCacheDir = t.TempDir(), t.TempDir()
	cert, err := os.ReadFile(filepath.FromSlash("../../../../internal/testdata/self-signed.crt"))
	if err != nil {
		t.Fatal(err)
	}
	for store, data := range map[string][]byte{
		"ca/valid":               cert,
		"signingAuthority/valid": cert,
		"ca/empty":               nil,
		"ca/nested/subdir":       nil,
		"ca/broken":              []byte("invalid certificate"),
	} {
		path := filepath.Join(dir.UserConfigDir, dir.X509TrustStoreDir(store))
		if err := os.MkdirAll(path, 0700); err != nil {
			t.Fatal(err)
		}
		if data != nil {
			if err := os.WriteFile(filepath.Join(path, "test.crt"), data, 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestVerifyChecksTrustStoresBeforeListingSignatures(t *testing.T) {
	setupTrustStores(t)
	strict := trustpolicy.SignatureVerification{VerificationLevel: "strict"}
	permissive := trustpolicy.SignatureVerification{VerificationLevel: "permissive"}
	audit := trustpolicy.SignatureVerification{VerificationLevel: "audit"}
	skip := trustpolicy.SignatureVerification{VerificationLevel: "skip"}
	conditional := strict
	conditional.VerifyTimestamp = trustpolicy.OptionAfterCertExpiry
	logOnly := strict
	logOnly.Override = map[trustpolicy.ValidationType]trustpolicy.ValidationAction{trustpolicy.TypeAuthenticity: trustpolicy.ActionLog}
	tests := []struct {
		name     string
		level    trustpolicy.SignatureVerification
		stores   []string
		wantList bool
		wantErr  string
	}{
		{"valid exact match", strict, []string{"ca:valid"}, true, ""},
		{"missing store", strict, []string{"ca:missing"}, false, "notation cert add"},
		{"empty store", strict, []string{"ca:empty"}, false, "no x509 certificates"},
		{"malformed certificate", strict, []string{"ca:broken"}, false, "test.crt"},
		{"directory in store", strict, []string{"ca:nested"}, false, "not a regular file"},
		{"second store missing", strict, []string{"ca:valid", "ca:missing"}, false, "missing"},
		{"missing authority", strict, []string{"signingAuthority:missing"}, false, "missing"},
		{"valid CA alternative", strict, []string{"signingAuthority:missing", "ca:valid"}, true, ""},
		{"valid authority alternative", strict, []string{"ca:missing", "signingAuthority:valid"}, true, ""},
		{"timestamp only", strict, []string{"tsa:missing"}, false, "ca or signingAuthority"},
		{"required timestamp", strict, []string{"ca:valid", "tsa:missing"}, false, "missing"},
		{"conditional timestamp", conditional, []string{"ca:valid", "tsa:missing"}, true, ""},
		{"logged timestamp", permissive, []string{"ca:valid", "tsa:missing"}, true, ""},
		{"audit", audit, []string{"ca:missing"}, true, ""},
		{"authenticity override", logOnly, []string{"ca:missing"}, true, ""},
		{"skip", skip, nil, false, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc := dummyOCIPolicyDocument(false)
			policy := &doc.TrustPolicies[0]
			policy.SignatureVerification = tt.level
			policy.TrustStores = tt.stores
			if tt.level.VerificationLevel == "skip" {
				policy.TrustedIdentities = nil
			}
			ref := policy.RegistryScopes[0] + "@" + digest.FromString("artifact").String()
			// An invalid wildcard store must not affect the exact match.
			doc.TrustPolicies = append(doc.TrustPolicies, trustpolicy.OCITrustPolicy{
				Name:                  "fallback",
				RegistryScopes:        []string{"*"},
				SignatureVerification: strict,
				TrustStores:           []string{"ca:unrelated"},
				TrustedIdentities:     []string{"*"},
			})
			data, err := json.Marshal(doc)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir.UserConfigDir, dir.PathOCITrustPolicy), data, 0600); err != nil {
				t.Fatal(err)
			}
			v, err := GetVerifier(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			repo := &unsignedRepository{}
			outcomes, err := v.Verify(t.Context(), repo, notation.VerifyOptions{ArtifactReference: ref, MaxSignatureAttempts: 1})
			if repo.listed != tt.wantList {
				t.Fatalf("ListSignatures called = %v, want %v (error: %v)", repo.listed, tt.wantList, err)
			}
			if tt.wantList {
				if !errors.As(err, &notation.SignatureRetrievalFailedError{}) {
					t.Fatalf("expected unsigned artifact error, got %v", err)
				}
				return
			}
			err = ComposeVerificationFailurePrintout(outcomes, ref, err)
			if tt.wantErr == "" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("expected error containing %q, got %v", tt.wantErr, err)
			}
			if strings.Contains(err.Error(), "%!") {
				t.Fatalf("malformed error message: %v", err)
			}
		})
	}
}

func TestGetBlobVerifier(t *testing.T) {
	defer func(oldConfiDir, oldCacheDir string) {
		dir.UserConfigDir = oldConfiDir
		dir.UserCacheDir = oldCacheDir
	}(dir.UserConfigDir, dir.UserCacheDir)

	t.Run("blob success", func(t *testing.T) {
		tempRoot := t.TempDir()
		dir.UserConfigDir = tempRoot
		path := filepath.Join(tempRoot, "trustpolicy.blob.json")
		policyJson, _ := json.Marshal(dummyBlobPolicyDocument(false))
		if err := os.WriteFile(path, policyJson, 0600); err != nil {
			t.Fatalf("write blob policy file failed. Error: %v", err)
		}
		t.Cleanup(func() { os.RemoveAll(tempRoot) })

		_, err := GetBlobVerifier(context.Background())
		if err != nil {
			t.Fatal(err)
		}
	})

	t.Run("non-existing blob trust policy", func(t *testing.T) {
		dir.UserConfigDir = "/"
		expectedErrMsg := "trust policy is not present. To create a trust policy, see: https://notaryproject.dev/docs/quickstart/#create-a-trust-policy"
		_, err := GetBlobVerifier(context.Background())
		if err == nil || err.Error() != expectedErrMsg {
			t.Fatalf("expected %s, but got %s", expectedErrMsg, err)
		}
	})

	t.Run("invalid blob trust policy", func(t *testing.T) {
		tempRoot := t.TempDir()
		dir.UserConfigDir = tempRoot
		path := filepath.Join(tempRoot, "trustpolicy.blob.json")
		policyJson, _ := json.Marshal(dummyBlobPolicyDocument(true))
		if err := os.WriteFile(path, policyJson, 0600); err != nil {
			t.Fatalf("write blob policy file failed. Error: %v", err)
		}
		t.Cleanup(func() { os.RemoveAll(tempRoot) })

		expectedErrMsg := "blob trust policy document has empty version, version must be specified"
		_, err := GetBlobVerifier(context.Background())
		if err == nil || err.Error() != expectedErrMsg {
			t.Fatalf("expected %s, but got %s", expectedErrMsg, err)
		}
	})
}

func dummyOCIPolicyDocument(invalid bool) trustpolicy.OCIDocument {
	if invalid {
		return trustpolicy.OCIDocument{
			Version: "",
		}
	}
	return trustpolicy.OCIDocument{
		Version: "1.0",
		TrustPolicies: []trustpolicy.OCITrustPolicy{
			{
				Name:                  "test-oci-statement",
				RegistryScopes:        []string{"registry.acme-rockets.io/software/net-monitor"},
				SignatureVerification: trustpolicy.SignatureVerification{VerificationLevel: "strict"},
				TrustStores:           []string{"ca:valid-trust-store", "signingAuthority:valid-trust-store"},
				TrustedIdentities:     []string{"x509.subject:CN=Notation Test Root,O=Notation,L=Seattle,ST=WA,C=US"},
			},
		},
	}
}

func dummyBlobPolicyDocument(invalid bool) trustpolicy.BlobDocument {
	if invalid {
		return trustpolicy.BlobDocument{
			Version: "",
		}
	}
	return trustpolicy.BlobDocument{
		Version: "1.0",
		TrustPolicies: []trustpolicy.BlobTrustPolicy{
			{
				Name:                  "test-blob-statement",
				SignatureVerification: trustpolicy.SignatureVerification{VerificationLevel: "strict"},
				TrustStores:           []string{"ca:valid-trust-store", "signingAuthority:valid-trust-store"},
				TrustedIdentities:     []string{"x509.subject:CN=Notation Test Root,O=Notation,L=Seattle,ST=WA,C=US"},
			},
			{
				Name:                  "test-blob-statement-global",
				SignatureVerification: trustpolicy.SignatureVerification{VerificationLevel: "strict"},
				TrustStores:           []string{"ca:valid-trust-store", "signingAuthority:valid-trust-store"},
				TrustedIdentities:     []string{"x509.subject:CN=Notation Test Root,O=Notation,L=Seattle,ST=WA,C=US"},
				GlobalPolicy:          true,
			},
		},
	}
}

func TestBlobVerificateFailure(t *testing.T) {
	var outcomes []*notation.VerificationOutcome
	expectedErrMsg := "provided signature verification failed against blob myblob"
	err := ComposeBlobVerificationFailurePrintout(outcomes, "myblob", nil)
	if err == nil || err.Error() != expectedErrMsg {
		t.Fatalf("expected %s, but got %s", expectedErrMsg, err)
	}
}
