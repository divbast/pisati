// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// Command capture is an ActivityPub account that records the signed
// requests other servers send it, so that they can become test fixtures.
// It is capture@<host>: WebFinger and its actor answer anyone. Its inbox
// answers the first draft-cavage request of each signature key and body
// 401, as a server that cannot verify it does, so that a sender that
// tries again with RFC 9421, as Mastodon does, sends a second request;
// that one, and every other, is answered 202. GoToSocial takes the 401 as
// final and sends no second request. Every signed request it is sent is
// recorded, with what it answered, and GET /captured gives the records as
// JSON. It keeps no state on disk, and holds no secret of anyone else's:
// its own key is made at each start.
//
// Usage:
//
//	capture -host capture.interop.test -listen :8080
package main

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"
)

// The bounds of what capture keeps and reads.
const (
	// maxBody is the largest body it reads; an activity is a few KiB.
	maxBody = 256 << 10
	// maxRecords is how many requests it records; a run sends a few.
	maxRecords = 200
	// keyBits is the size of its own key.
	keyBits = 2048
	// stopWithin is how long it takes to finish what it serves when told
	// to stop.
	stopWithin = 5 * time.Second
)

// activityJSON is the type of every document capture serves.
const activityJSON = "application/activity+json"

// Record is a signed request as it arrived, and what capture answered.
type Record struct {
	Method string      `json:"method"`
	URI    string      `json:"uri"`
	Host   string      `json:"host"`
	Header http.Header `json:"header"`
	Body   []byte      `json:"body"`
	Status int         `json:"status"`
}

// server is the account, its key and its records.
type server struct {
	host    string
	keyPEM  string
	mu      sync.Mutex
	records []Record
	seen    map[string]bool
}

func main() {
	logger := slog.New(slog.NewTextHandler(os.Stderr, nil))
	if err := run(logger, os.Args[1:]); err != nil {
		logger.Error("capture stopped", "error", err)
		os.Exit(1)
	}
}

// run parses args, serves until a signal, and stops.
func run(logger *slog.Logger, args []string) error {
	fs := flag.NewFlagSet("capture", flag.ContinueOnError)
	host := fs.String("host", "", "the host name the account is at")
	listen := fs.String("listen", ":8080", "the address to listen on")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *host == "" {
		return errors.New("capture needs -host")
	}
	key, err := rsa.GenerateKey(rand.Reader, keyBits)
	if err != nil {
		return fmt.Errorf("making the key: %w", err)
	}
	der, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		return fmt.Errorf("encoding the key: %w", err)
	}
	s := &server{
		host:   *host,
		keyPEM: string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})),
		seen:   map[string]bool{},
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	srv := &http.Server{
		Addr:              *listen,
		Handler:           s,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		MaxHeaderBytes:    64 << 10,
	}
	failed := make(chan error, 1)
	go func() { failed <- srv.ListenAndServe() }()
	logger.Info("capture is serving", "host", *host, "listen", *listen)
	select {
	case err := <-failed:
		return err
	case <-ctx.Done():
	}
	drain, cancel := context.WithTimeout(context.WithoutCancel(ctx), stopWithin)
	defer cancel()
	if err := srv.Shutdown(drain); err != nil {
		return fmt.Errorf("stopping: %w", err)
	}
	return nil
}

// ServeHTTP answers r: capture serves a few fixed paths, so it routes them
// itself.
func (s *server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	actor := "https://" + s.host + "/users/capture"
	switch r.Method + " " + r.URL.Path {
	case "GET /healthz":
		w.WriteHeader(http.StatusOK)
	case "GET /.well-known/webfinger":
		if q := r.URL.Query().Get("resource"); q != "acct:capture@"+s.host && q != actor {
			http.NotFound(w, r)
			return
		}
		writeJSON(w, "application/jrd+json", map[string]any{
			"subject": "acct:capture@" + s.host,
			"aliases": []string{actor},
			"links":   []map[string]string{{"rel": "self", "type": activityJSON, "href": actor}},
		})
	case "GET /users/capture":
		s.record(r, nil, http.StatusOK)
		writeJSON(w, activityJSON, map[string]any{
			"@context":                  []string{"https://www.w3.org/ns/activitystreams", "https://w3id.org/security/v1"},
			"id":                        actor,
			"type":                      "Person",
			"preferredUsername":         "capture",
			"name":                      "capture",
			"url":                       actor,
			"inbox":                     actor + "/inbox",
			"outbox":                    actor + "/outbox",
			"followers":                 actor + "/followers",
			"following":                 actor + "/following",
			"endpoints":                 map[string]string{"sharedInbox": "https://" + s.host + "/inbox"},
			"publicKey":                 map[string]string{"id": actor + "#main-key", "owner": actor, "publicKeyPem": s.keyPEM},
			"manuallyApprovesFollowers": false,
			"discoverable":              false,
		})
	case "GET /users/capture/outbox", "GET /users/capture/followers", "GET /users/capture/following":
		s.record(r, nil, http.StatusOK)
		writeJSON(w, activityJSON, map[string]any{
			"@context": "https://www.w3.org/ns/activitystreams", "id": "https://" + s.host + r.URL.Path,
			"type": "OrderedCollection", "totalItems": 0,
		})
	case "POST /users/capture/inbox", "POST /inbox":
		s.inbox(w, r)
	case "GET /captured":
		s.mu.Lock()
		defer s.mu.Unlock()
		writeJSON(w, "application/json", s.records)
	default:
		http.NotFound(w, r)
	}
}

// inbox answers the first draft-cavage request of each key and body 401,
// and every other request 202, and records it.
func (s *server) inbox(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
	if err != nil {
		http.Error(w, "too large", http.StatusRequestEntityTooLarge)
		return
	}
	status := http.StatusAccepted
	if r.Header.Get("Signature") != "" && r.Header.Get("Signature-Input") == "" {
		sum := sha256.Sum256(append([]byte(r.Header.Get("Signature")+"\n"), body...))
		first := cavageKey(r.Header.Get("Signature")) + " " + hex.EncodeToString(sum[:8])
		s.mu.Lock()
		if !s.seen[first] {
			s.seen[first] = true
			status = http.StatusUnauthorized
		}
		s.mu.Unlock()
	}
	s.record(r, body, status)
	w.WriteHeader(status)
}

// cavageKey returns the keyId a draft-cavage Signature field names, or the
// field itself when it names none.
func cavageKey(field string) string {
	const name = `keyId="`
	for i := 0; i+len(name) <= len(field); i++ {
		if field[i:i+len(name)] != name {
			continue
		}
		rest := field[i+len(name):]
		for j := range len(rest) {
			if rest[j] == '"' {
				return rest[:j]
			}
		}
	}
	return field
}

// record keeps r, with body and the status it was answered, when it is
// signed and there is room.
func (s *server) record(r *http.Request, body []byte, status int) {
	if r.Header.Get("Signature") == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.records) >= maxRecords {
		return
	}
	s.records = append(s.records, Record{
		Method: r.Method, URI: r.RequestURI, Host: r.Host, Header: r.Header.Clone(), Body: body, Status: status,
	})
}

// writeJSON answers with v as JSON of the type kind.
func writeJSON(w http.ResponseWriter, kind string, v any) {
	w.Header().Set("Content-Type", kind)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		http.Error(w, "encoding failed", http.StatusInternalServerError)
	}
}
