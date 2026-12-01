// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"flag"
	"fmt"
	"log"
	"os"
	"sync"
	"time"

	"github.com/mmt-studio/railway-apps-go/libs/railway-common/kmc137"
)

var (
	subset137Listen = flag.String("subset137-listen", "",
		"SUBSET-137 TLS listen address for the Home KMC, e.g. 127.0.0.1:13700; empty disables")
	subset137Cert = flag.String("subset137-server-cert", "",
		"Home KMC TLS server certificate PEM")
	subset137Key = flag.String("subset137-server-key", "",
		"Home KMC TLS server private key PEM")
	subset137ClientCA = flag.String("subset137-client-ca", "",
		"CA bundle used to authenticate KMAC entity client certificates")
	subset137LocalID = flag.String("subset137-local-id", "01000001",
		"Home KMC ETCS-ID-EXP as eight hex digits")
	subset137PeerID = flag.String("subset137-peer-id", "0200002a",
		"Expected KMAC entity ETCS-ID-EXP as eight hex digits")
	subset137LinkedID = flag.String("subset137-linked-id", "03000007",
		"Peer KMAC entity linked to the provisioned key, as eight hex digits")
	subset137KeyHex = flag.String("subset137-bootstrap-key", "",
		"24-byte KMAC as 48 hex digits; enables one add/update/check/delete lifecycle per connecting entity")
)

type subset137ServerState struct {
	mu        sync.RWMutex
	listening bool
	connected bool
	completed bool
	tls       string
	lastError string
	result    kmc137.ExerciseResult
}

func (s *subset137ServerState) snapshot() map[string]any {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return map[string]any{
		"listening": s.listening, "connected": s.connected,
		"completed": s.completed, "tls": s.tls,
		"last_error": s.lastError, "result": s.result,
	}
}

func loadClientCAPool(path string) (*x509.CertPool, error) {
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

func startSubset137Server(ctx context.Context, logger *log.Logger,
	state *subset137ServerState) error {
	if *subset137Listen == "" {
		return nil
	}
	if *subset137Cert == "" || *subset137Key == "" || *subset137ClientCA == "" || *subset137KeyHex == "" {
		return fmt.Errorf("-subset137-listen requires server cert/key, client CA, and -subset137-bootstrap-key")
	}
	local, err := kmc137.ParseEntityID(*subset137LocalID)
	if err != nil {
		return err
	}
	peer, err := kmc137.ParseEntityID(*subset137PeerID)
	if err != nil {
		return err
	}
	linked, err := kmc137.ParseEntityID(*subset137LinkedID)
	if err != nil {
		return err
	}
	rawKey, err := hex.DecodeString(*subset137KeyHex)
	if err != nil || len(rawKey) != kmc137.KMACLength {
		return fmt.Errorf("-subset137-bootstrap-key must be exactly 48 hex digits")
	}
	certificate, err := tls.LoadX509KeyPair(*subset137Cert, *subset137Key)
	if err != nil {
		return fmt.Errorf("load SUBSET-137 server certificate: %w", err)
	}
	clientCAs, err := loadClientCAPool(*subset137ClientCA)
	if err != nil {
		return fmt.Errorf("load SUBSET-137 client CA: %w", err)
	}
	listener, err := tls.Listen("tcp", *subset137Listen, &tls.Config{
		MinVersion:   tls.VersionTLS13,
		Certificates: []tls.Certificate{certificate},
		ClientAuth:   tls.RequireAndVerifyClientCert,
		ClientCAs:    clientCAs,
	})
	if err != nil {
		return fmt.Errorf("listen SUBSET-137: %w", err)
	}
	state.mu.Lock()
	state.listening = true
	state.mu.Unlock()
	logger.Printf("SUBSET-137 Home KMC listening on %s (mTLS, TLS 1.3)", *subset137Listen)

	go func() {
		<-ctx.Done()
		_ = listener.Close()
	}()
	go func() {
		defer listener.Close()
		for {
			conn, acceptErr := listener.Accept()
			if acceptErr != nil {
				if ctx.Err() == nil {
					state.mu.Lock()
					state.lastError = acceptErr.Error()
					state.mu.Unlock()
				}
				return
			}
			tlsConn := conn.(*tls.Conn)
			if handshakeErr := tlsConn.HandshakeContext(ctx); handshakeErr != nil {
				_ = conn.Close()
				state.mu.Lock()
				state.lastError = handshakeErr.Error()
				state.mu.Unlock()
				continue
			}
			state.mu.Lock()
			state.connected = true
			state.tls = tlsVersionName(tlsConn.ConnectionState().Version)
			state.mu.Unlock()

			entry := kmc137.KeyEntry{
				ID:        kmc137.KeyID{Issuer: local, Serial: uint32(time.Now().Unix())},
				Recipient: peer,
				Peers:     []kmc137.EntityID{linked},
				Validity:  [8]byte{0x00, 0x01, 0x01, 0x26, 0xff, 0xff, 0xff, 0xff},
			}
			copy(entry.KMAC[:], rawKey)
			updatedValidity := [8]byte{0x00, 0x01, 0x01, 0x26, 0x00, 0x01, 0x01, 0x27}
			result, exerciseErr := kmc137.ExerciseKMACEntity(ctx, tlsConn,
				local, peer, entry, updatedValidity,
				[]kmc137.EntityID{linked, peer})
			_ = conn.Close()
			state.mu.Lock()
			state.result = result
			if exerciseErr != nil {
				state.lastError = exerciseErr.Error()
			} else {
				state.completed = true
				state.lastError = ""
			}
			state.mu.Unlock()
			if exerciseErr != nil {
				logger.Printf("SUBSET-137 lifecycle failed: %v", exerciseErr)
				continue
			}
			logger.Printf("SUBSET-137 lifecycle complete for KMAC entity %s", peer)
			return
		}
	}()
	return nil
}

func tlsVersionName(version uint16) string {
	if version == tls.VersionTLS13 {
		return "TLS1.3"
	}
	return fmt.Sprintf("0x%04x", version)
}
