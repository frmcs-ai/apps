// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"flag"
	"fmt"
	"log"
	"os"
	"sync"
	"time"

	"github.com/mmt-studio/railway-apps-go/libs/railway-common/kmc137"
)

var (
	subset137Endpoint = flag.String("subset137-endpoint", "",
		"Home KMC TCP/TLS endpoint, e.g. 127.0.0.1:13700; empty disables")
	subset137ClientCert = flag.String("subset137-client-cert", "",
		"KMAC entity TLS client certificate PEM")
	subset137ClientKey = flag.String("subset137-client-key", "",
		"KMAC entity TLS client private key PEM")
	subset137ServerCA = flag.String("subset137-server-ca", "",
		"CA bundle used to verify the Home KMC server certificate")
	subset137ServerName = flag.String("subset137-server-name", "",
		"Expected Home KMC TLS server name; defaults to endpoint host")
	subset137EntityID = flag.String("subset137-entity-id", "0200002a",
		"KMAC entity ETCS-ID-EXP as eight hex digits")
	subset137HomeID = flag.String("subset137-home-id", "01000001",
		"Home KMC ETCS-ID-EXP as eight hex digits")
)

type subset137EntityState struct {
	mu        sync.RWMutex
	store     *kmc137.Store
	connected bool
	completed bool
	tls       string
	lastError string
}

func newSubset137EntityState() *subset137EntityState {
	return &subset137EntityState{store: kmc137.NewStore()}
}

func (s *subset137EntityState) snapshot() map[string]any {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return map[string]any{
		"connected": s.connected, "completed": s.completed,
		"tls": s.tls, "last_error": s.lastError,
		"store": s.store.Stats(),
	}
}

func loadSubset137Roots(path string) (*x509.CertPool, error) {
	pem, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(pem) {
		return nil, fmt.Errorf("no certificates found in %s", path)
	}
	return pool, nil
}

func startSubset137Entity(ctx context.Context, logger *log.Logger,
	state *subset137EntityState) error {
	if *subset137Endpoint == "" {
		return nil
	}
	if *subset137ClientCert == "" || *subset137ClientKey == "" || *subset137ServerCA == "" {
		return fmt.Errorf("-subset137-endpoint requires client cert/key and server CA")
	}
	entity, err := kmc137.ParseEntityID(*subset137EntityID)
	if err != nil {
		return err
	}
	home, err := kmc137.ParseEntityID(*subset137HomeID)
	if err != nil {
		return err
	}
	certificate, err := tls.LoadX509KeyPair(*subset137ClientCert, *subset137ClientKey)
	if err != nil {
		return fmt.Errorf("load SUBSET-137 client certificate: %w", err)
	}
	roots, err := loadSubset137Roots(*subset137ServerCA)
	if err != nil {
		return fmt.Errorf("load SUBSET-137 server CA: %w", err)
	}
	config := &tls.Config{
		MinVersion:   tls.VersionTLS13,
		Certificates: []tls.Certificate{certificate},
		RootCAs:      roots,
		ServerName:   *subset137ServerName,
	}

	go func() {
		for ctx.Err() == nil {
			dialer := &tls.Dialer{Config: config}
			conn, dialErr := dialer.DialContext(ctx, "tcp", *subset137Endpoint)
			if dialErr != nil {
				state.mu.Lock()
				state.lastError = dialErr.Error()
				state.mu.Unlock()
				select {
				case <-ctx.Done():
					return
				case <-time.After(300 * time.Millisecond):
					continue
				}
			}
			tlsConn := conn.(*tls.Conn)
			state.mu.Lock()
			state.connected = true
			state.tls = entityTLSVersion(tlsConn.ConnectionState().Version)
			state.lastError = ""
			state.mu.Unlock()
			serveErr := kmc137.ServeEntity(ctx, tlsConn, entity, home, state.store)
			_ = conn.Close()
			state.mu.Lock()
			if serveErr != nil {
				state.lastError = serveErr.Error()
			} else {
				state.completed = true
				state.lastError = ""
			}
			state.mu.Unlock()
			if serveErr == nil {
				logger.Printf("SUBSET-137 KMAC entity lifecycle complete with Home KMC %s", home)
				return
			}
			logger.Printf("SUBSET-137 KMAC entity session failed: %v", serveErr)
		}
	}()
	return nil
}

func entityTLSVersion(version uint16) string {
	if version == tls.VersionTLS13 {
		return "TLS1.3"
	}
	return fmt.Sprintf("0x%04x", version)
}
