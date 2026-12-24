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

package revocation

import (
	"context"
	"net/http"
	"os"
	"runtime"
	"testing"
	"time"

	corecrl "github.com/notaryproject/notation-core-go/revocation/crl"
	"github.com/notaryproject/notation-core-go/revocation/purpose"
	"github.com/notaryproject/notation-go/dir"
	"github.com/notaryproject/notation/v2/internal/httputil"
)

func TestNewRevocationValidator(t *testing.T) {
	defer func(oldCacheDir string) {
		dir.UserCacheDir = oldCacheDir
	}(dir.UserCacheDir)

	t.Run("Success", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("skipping test on Windows")
		}
		if _, err := NewRevocationValidator(context.Background(), purpose.Timestamping, DefaultOCSPTimeout); err != nil {
			t.Fatal(err)
		}
	})

	tempRoot := t.TempDir()
	t.Run("Success but without permission to create cache directory", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("skipping test on Windows")
		}
		dir.UserCacheDir = tempRoot
		if err := os.Chmod(tempRoot, 0); err != nil {
			t.Fatal(err)
		}
		defer func() {
			// restore permission
			if err := os.Chmod(tempRoot, 0755); err != nil {
				t.Fatalf("failed to change permission: %v", err)
			}
		}()
		if _, err := NewRevocationValidator(context.Background(), purpose.Timestamping, DefaultOCSPTimeout); err != nil {
			t.Fatal(err)
		}
	})
}

func TestNewRevocationValidatorInvalidTimeout(t *testing.T) {
	for _, timeout := range []time.Duration{0, -time.Second} {
		if _, err := NewRevocationValidator(context.Background(), purpose.Timestamping, timeout); err == nil {
			t.Fatalf("expected error for OCSP timeout %v, got nil", timeout)
		}
	}
}

func TestNilError(t *testing.T) {
	_, err := corecrl.NewHTTPFetcher(httputil.NewClient(context.Background(), &http.Client{Timeout: 5 * time.Second}))
	if err != nil {
		t.Fatal(err)
	}

	_, err = dir.CacheFS().SysPath(dir.PathCRLCache)
	if err != nil {
		t.Fatal(err)
	}
}
