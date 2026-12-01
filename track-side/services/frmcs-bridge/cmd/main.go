// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// frmcs-bridge — oneM2M (sibling mmt-m2m CSE) → FRMCS application bridge.
//
// One-way orchestrator: subscribes to oneM2M containers selected by a
// declarative JSON rule set, evaluates per-event conditions, and POSTs
// rendered bodies to the trackside FRMCS service endpoints
// (advisory-messaging /advisory, trackside-warning /warn, tcms /telegram,
// pis /announce). The bridge holds no TS_APP session of its own.
//
// Transport: all CSE and downstream calls are HTTP/HTTPS over IP. The
// future "WAN-via-5G-infrastructure" deployment is transparent — the
// OS routing table picks the egress, the application binds nothing.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
)

func main() {
	var (
		cseURL       = flag.String("cse-url", "", "oneM2M CSE base URL (e.g. http://localhost:8000)")
		cseBase      = flag.String("cse-base", "id-in", "CSE Base resource (matches mmt-m2m CSE_ID)")
		cseOrigin    = flag.String("cse-origin", "", "X-M2M-Origin header (default: -ae-rn)")
		cseToken     = flag.String("cse-token", "", "Bearer token for the CSE (mmt-m2m JWT or API key)")
		cseCA        = flag.String("cse-ca", "", "PEM bundle for verifying the CSE TLS cert (empty = system roots / HTTP dev)")
		cseInsecure  = flag.Bool("cse-insecure-skip-verify", false, "DEV ONLY: skip CSE TLS verification")
		aeRN         = flag.String("ae-rn", "frmcs-bridge", "AE resource name to register")
		aeAPI        = flag.String("ae-api", "N.mmt.frmcs-bridge", "AE app-ID")
		rulesFile    = flag.String("rules-file", "", "Path to JSON rule set")
		notifyListen = flag.String("notify-listen", ":9090", "Bind address for inbound CSE notifications")
		notifyPublic = flag.String("notify-public-url", "", "URL the CSE should POST to (e.g. http://bridge:9090/notify)")
		servicesMap  = flag.String("services-map", "", "Comma list name=url, e.g. advisory-messaging=http://localhost:8082,trackside-warning=http://localhost:8084")
		rediscover   = flag.Duration("rediscover-interval", 60*time.Second, "How often to re-scan for new matching containers")
		statusAddr   = flag.String("status-addr", "", "HTTP /healthz + /status bind address (empty = disabled)")
		subPrefix    = flag.String("sub-prefix", "frmcs", "Prefix used when minting subscription resource names")
	)
	flag.Parse()

	logger := log.New(os.Stderr, "[frmcs-bridge] ", log.LstdFlags|log.Lmicroseconds)

	if *cseURL == "" || *rulesFile == "" || *notifyPublic == "" {
		logger.Println("frmcs-bridge — oneM2M → FRMCS rule-driven bridge")
		logger.Println("Required: -cse-url, -rules-file, -notify-public-url")
		flag.Usage()
		os.Exit(2)
	}

	origin := *cseOrigin
	if origin == "" {
		origin = *aeRN
	}
	// Automation supplies the ephemeral CSE credential through the
	// environment so it never appears in ps output or a captured command
	// line.  The explicit flag remains available for interactive use.
	if *cseToken == "" {
		*cseToken = os.Getenv("FRMCS_ONEM2M_CSE_TOKEN")
	}

	services, err := parseServicesMap(*servicesMap)
	if err != nil {
		logger.Fatalf("services-map: %v", err)
	}
	if len(services) == 0 {
		logger.Println("warning: -services-map empty; every dispatch will fail")
	}

	rules, err := LoadRules(*rulesFile)
	if err != nil {
		logger.Fatalf("rules: %v", err)
	}
	logger.Printf("loaded %d rule(s) from %s", len(rules.Rules), *rulesFile)
	if errs := rules.Validate(services); len(errs) > 0 {
		for _, e := range errs {
			logger.Printf("rule validation: %v", e)
		}
		logger.Fatalf("aborting on %d rule validation error(s)", len(errs))
	}

	tlsCfg, err := buildTLSConfig(*cseCA, *cseInsecure)
	if err != nil {
		logger.Fatalf("cse-ca: %v", err)
	}
	m2m := NewM2MClient(M2MConfig{
		BaseURL:   strings.TrimRight(*cseURL, "/"),
		CSEBase:   *cseBase,
		Origin:    origin,
		Token:     *cseToken,
		TLSConfig: tlsCfg,
		Logger:    logger,
	})

	fanout := NewFanout(services, logger)

	bridge := NewBridge(BridgeConfig{
		Rules:              rules,
		M2M:                m2m,
		Fanout:             fanout,
		AEResourceName:     *aeRN,
		AEAppID:            *aeAPI,
		NotifyPublicURL:    *notifyPublic,
		SubscriptionPrefix: *subPrefix,
		RediscoverInterval: *rediscover,
		Logger:             logger,
	})

	notify := NewNotifyServer(*notifyListen, bridge, logger)
	status := NewStatusServer(*statusAddr, bridge, logger)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := notify.Start(ctx); err != nil {
		logger.Fatalf("notify server: %v", err)
	}
	if err := status.Start(ctx); err != nil {
		logger.Fatalf("status server: %v", err)
	}

	logger.Printf("startup: cse=%s base=%s ae=%s notify=%s", *cseURL, *cseBase, *aeRN, *notifyPublic)
	if err := bridge.Run(ctx); err != nil {
		logger.Fatalf("bridge: %v", err)
	}
	logger.Println("shutdown complete")
}

func parseServicesMap(s string) (map[string]string, error) {
	out := map[string]string{}
	if strings.TrimSpace(s) == "" {
		return out, nil
	}
	for _, kv := range strings.Split(s, ",") {
		kv = strings.TrimSpace(kv)
		if kv == "" {
			continue
		}
		eq := strings.IndexByte(kv, '=')
		if eq <= 0 || eq == len(kv)-1 {
			return nil, fmt.Errorf("malformed entry %q (expect name=url)", kv)
		}
		name := strings.TrimSpace(kv[:eq])
		url := strings.TrimRight(strings.TrimSpace(kv[eq+1:]), "/")
		if _, dup := out[name]; dup {
			return nil, fmt.Errorf("duplicate service %q", name)
		}
		out[name] = url
	}
	return out, nil
}
