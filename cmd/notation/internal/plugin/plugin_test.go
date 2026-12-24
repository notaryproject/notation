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

package plugin

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sirupsen/logrus"

	"github.com/notaryproject/notation-go/log"
)

func TestDownloadPluginFromURL_ContextCanceled(t *testing.T) {
	requestStarted := make(chan struct{})
	release := make(chan struct{})
	var released atomic.Bool
	releaseServer := func() {
		if released.CompareAndSwap(false, true) {
			close(release)
		}
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(requestStarted)
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	defer server.Close()
	defer releaseServer()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	errCh := make(chan error, 1)
	go func() {
		errCh <- DownloadPluginFromURL(ctx, server.URL+"/plugin.tar.gz", io.Discard)
	}()

	select {
	case <-requestStarted:
	case <-time.After(5 * time.Second):
		releaseServer()
		<-errCh
		t.Fatal("timed out waiting for server to receive request")
	}

	cancel()

	var err error
	select {
	case err = <-errCh:
	case <-time.After(2 * time.Second):
		releaseServer()
		<-errCh
		t.Fatal("DownloadPluginFromURL() did not return promptly after context cancellation")
	}

	if !errors.Is(err, context.Canceled) {
		t.Fatalf("DownloadPluginFromURL() error = %v, want context.Canceled", err)
	}
}

func TestDownloadPluginFromURL_ContextCanceledDuringRetryBackoff(t *testing.T) {
	var attempts atomic.Int32
	firstAttemptDone := make(chan struct{})

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if attempts.Add(1) == 1 {
			w.Header().Set("Retry-After", "3")
			w.WriteHeader(http.StatusTooManyRequests)
			close(firstAttemptDone)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	errCh := make(chan error, 1)
	go func() {
		errCh <- DownloadPluginFromURL(ctx, server.URL+"/plugin.tar.gz", io.Discard)
	}()

	select {
	case <-firstAttemptDone:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for first server response")
	}

	cancel()

	var err error
	select {
	case err = <-errCh:
	case <-time.After(2 * time.Second):
		t.Fatal("DownloadPluginFromURL() did not return promptly after context cancellation during retry backoff")
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("DownloadPluginFromURL() error = %v, want context.Canceled", err)
	}
	if got := attempts.Load(); got != 1 {
		t.Fatalf("DownloadPluginFromURL() made %d attempts, want 1 after context cancellation", got)
	}
}

func TestDownloadPluginFromURL_DebugLogsHTTPRequestAndResponse(t *testing.T) {
	var out bytes.Buffer
	logger := logrus.New()
	logger.SetFormatter(&logrus.TextFormatter{DisableQuote: true})
	logger.SetOutput(&out)
	logger.SetLevel(logrus.DebugLevel)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	}))
	defer server.Close()

	ctx := log.WithLogger(context.Background(), logger)
	if err := DownloadPluginFromURL(ctx, server.URL+"/plugin.tar.gz", io.Discard); err != nil {
		t.Fatalf("DownloadPluginFromURL() unexpected error: %v", err)
	}

	got := out.String()
	for _, want := range []string{
		"Request #",
		`> Request: "GET"`,
		"/plugin.tar.gz",
		"Response #",
		`< Response status: "200 OK"`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("debug log missing %q, got:\n%s", want, got)
		}
	}
}
