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

// Package verify provides utility methods related to verification commands.
package verify

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"strings"

	"github.com/notaryproject/notation-core-go/revocation/purpose"
	"github.com/notaryproject/notation-go"
	"github.com/notaryproject/notation-go/dir"
	"github.com/notaryproject/notation-go/plugin"
	"github.com/notaryproject/notation-go/registry"
	"github.com/notaryproject/notation-go/verifier"
	"github.com/notaryproject/notation-go/verifier/trustpolicy"
	"github.com/notaryproject/notation-go/verifier/truststore"

	clirev "github.com/notaryproject/notation/v2/internal/revocation"
)

// Verifier holds the trust configuration used for OCI signature verification.
type Verifier struct {
	verifier notation.Verifier
	policy   *trustpolicy.OCIDocument
	store    truststore.X509TrustStore
}

// GetVerifier creates a Verifier.
func GetVerifier(ctx context.Context) (*Verifier, error) {
	verifierOptions, err := newVerifierOptions(ctx)
	if err != nil {
		return nil, err
	}

	// trust policy and trust store
	x509TrustStore := truststore.NewX509TrustStore(dir.ConfigFS())
	policyDocument, err := trustpolicy.LoadOCIDocument()
	if err != nil {
		return nil, err
	}
	verifierOptions.OCITrustPolicy = policyDocument
	v, err := verifier.NewVerifierWithOptions(x509TrustStore, verifierOptions)
	if err != nil {
		return nil, err
	}
	return &Verifier{verifier: v, policy: policyDocument, store: x509TrustStore}, nil
}

// Verify checks the stores for the resolved reference before fetching signatures.
func (v *Verifier) Verify(ctx context.Context, repo registry.Repository, opts notation.VerifyOptions) ([]*notation.VerificationOutcome, error) {
	if err := v.validateTrustStores(ctx, opts.ArtifactReference); err != nil {
		return nil, err
	}
	_, outcomes, err := notation.Verify(ctx, v.verifier, repo, opts)
	return outcomes, err
}

func (v *Verifier) validateTrustStores(ctx context.Context, reference string) error {
	policy, err := v.policy.GetApplicableTrustPolicy(reference)
	if err != nil {
		return notation.NoApplicableTrustPolicyError{Msg: err.Error()}
	}
	level, err := policy.SignatureVerification.GetVerificationLevel()
	if err != nil {
		return err
	}
	if level.Enforcement[trustpolicy.TypeAuthenticity] != trustpolicy.ActionEnforce {
		return nil
	}

	// NewVerifierWithOptions has already validated the type:name format.
	stores := make(map[truststore.Type][]string)
	for _, entry := range policy.TrustStores {
		kind, name, _ := strings.Cut(entry, ":")
		storeType := truststore.Type(kind)
		stores[storeType] = append(stores[storeType], name)
	}
	check := func(storeType truststore.Type) error {
		for _, name := range stores[storeType] {
			if _, err := v.store.GetCertificates(ctx, storeType, name); err != nil {
				return err
			}
		}
		return nil
	}

	// The signing scheme is unknown until we fetch a signature. A signing
	// authority signature can succeed independently of the CA and TSA stores.
	if len(stores[truststore.TypeSigningAuthority]) > 0 {
		if err := check(truststore.TypeSigningAuthority); err == nil || len(stores[truststore.TypeCA]) == 0 {
			return err
		}
	}
	if len(stores[truststore.TypeCA]) == 0 {
		return fmt.Errorf("trust policy statement %q requires a ca or signingAuthority trust store to verify authenticity", policy.Name)
	}
	if err := check(truststore.TypeCA); err != nil {
		return err
	}
	// Conditional timestamp verification depends on the signing certificate.
	if level.Enforcement[trustpolicy.TypeAuthenticTimestamp] == trustpolicy.ActionEnforce &&
		policy.SignatureVerification.VerifyTimestamp != trustpolicy.OptionAfterCertExpiry {
		return check(truststore.TypeTSA)
	}
	return nil
}

// GetBlobVerifier creates a BlobVerifier.
func GetBlobVerifier(ctx context.Context) (notation.BlobVerifier, error) {
	verifierOptions, err := newVerifierOptions(ctx)
	if err != nil {
		return nil, err
	}

	// trust policy and trust store
	x509TrustStore := truststore.NewX509TrustStore(dir.ConfigFS())
	blobPolicyDocument, err := trustpolicy.LoadBlobDocument()
	if err != nil {
		return nil, err
	}
	verifierOptions.BlobTrustPolicy = blobPolicyDocument
	return verifier.NewVerifierWithOptions(x509TrustStore, verifierOptions)
}

// newVerifierOptions creates a verifier.VerifierOptions.
func newVerifierOptions(ctx context.Context) (verifier.VerifierOptions, error) {
	revocationCodeSigningValidator, err := clirev.NewRevocationValidator(ctx, purpose.CodeSigning)
	if err != nil {
		return verifier.VerifierOptions{}, err
	}
	revocationTimestampingValidator, err := clirev.NewRevocationValidator(ctx, purpose.Timestamping)
	if err != nil {
		return verifier.VerifierOptions{}, err
	}
	return verifier.VerifierOptions{
		RevocationCodeSigningValidator:  revocationCodeSigningValidator,
		RevocationTimestampingValidator: revocationTimestampingValidator,
		PluginManager:                   plugin.NewCLIManager(dir.PluginFS()),
	}, nil
}

// ComposeVerificationFailurePrintout composes verification failure print out.
func ComposeVerificationFailurePrintout(outcomes []*notation.VerificationOutcome, reference string, err error) error {
	if verificationErr := parseErrorOnVerificationFailure(err); verificationErr != nil {
		return verificationErr
	}
	if len(outcomes) == 0 {
		return fmt.Errorf("signature verification failed for all the signatures associated with %s", reference)
	}
	return nil
}

// ComposeBlobVerificationFailurePrintout composes blob verification failure
// print out.
func ComposeBlobVerificationFailurePrintout(outcomes []*notation.VerificationOutcome, blobPath string, err error) error {
	if verificationErr := parseErrorOnVerificationFailure(err); verificationErr != nil {
		return verificationErr
	}
	if len(outcomes) == 0 {
		return fmt.Errorf("provided signature verification failed against blob %s", blobPath)
	}
	return nil
}

// parseErrorOnVerificationFailure parses error on verification failure.
func parseErrorOnVerificationFailure(err error) error {
	if err == nil {
		return nil
	}

	var errTrustStore truststore.TrustStoreError
	if errors.As(err, &errTrustStore) {
		return formatTrustStoreError(errTrustStore)
	}

	var errCertificate truststore.CertificateError
	if errors.As(err, &errCertificate) {
		return formatTrustStoreError(errCertificate)
	}

	var errorVerificationFailed notation.VerificationFailedError
	if !errors.As(err, &errorVerificationFailed) {
		return fmt.Errorf("signature verification failed: %w", err)
	}
	return nil
}

func formatTrustStoreError(err error) error {
	if errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("%w. Use command 'notation cert add' to create and add trusted certificates to the trust store", err)
	}
	if cause := errors.Unwrap(err); cause != nil {
		return fmt.Errorf("%w. %w", err, cause)
	}
	return err
}
