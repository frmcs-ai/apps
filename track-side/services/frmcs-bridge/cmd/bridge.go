// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// Bridge — the orchestrator. Registers an AE on the CSE, discovers
// containers matching each rule's pattern, creates per-container
// subscriptions pointing back at the notification listener, and on
// inbound notification dispatches matching rules to the Fanout.
//
// Re-discovery runs on a fixed cadence so containers created after
// startup are picked up without restarting the bridge.
package main

import (
	"context"
	"fmt"
	"log"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// BridgeConfig pulls together everything Bridge needs at construction.
type BridgeConfig struct {
	Rules              *RuleSet
	M2M                *M2MClient
	Fanout             *Fanout
	AEResourceName     string
	AEAppID            string
	NotifyPublicURL    string        // full URL the CSE should POST to
	SubscriptionPrefix string        // mints subscription resource names
	RediscoverInterval time.Duration // 0 disables rediscovery
	Logger             *log.Logger
}

// Bridge keeps the live state: subscriptions keyed by their full
// hierarchical path (matching the sur field on incoming
// notifications), plus rolling counters.
type Bridge struct {
	cfg BridgeConfig

	mu       sync.RWMutex
	subs     map[string]*subscriptionBinding // key: sur (subscription path)
	knownCnt map[string]bool                 // discovered container paths (rel)

	notifications atomic.Uint64
	matched       atomic.Uint64
	skipped       atomic.Uint64
	dispatchOK    atomic.Uint64
	dispatchErr   atomic.Uint64
}

type subscriptionBinding struct {
	SubPath      string            // full hierarchical path of the <subscription>
	ContainerRel string            // path relative to CSEBase
	RuleIndex    int               // index into cfg.Rules.Rules
	Captures     map[string]string // pattern captures snapshot
	Labels       []string          // cached parent container labels (raw lbl array)
}

// NewBridge constructs a bridge in the unstarted state.
func NewBridge(cfg BridgeConfig) *Bridge {
	return &Bridge{
		cfg:      cfg,
		subs:     map[string]*subscriptionBinding{},
		knownCnt: map[string]bool{},
	}
}

// Run blocks until ctx is cancelled. Performs AE registration and
// initial discovery synchronously; subsequent re-discoveries are on
// a timer.
func (b *Bridge) Run(ctx context.Context) error {
	if err := b.bootstrap(ctx); err != nil {
		return err
	}
	if err := b.discoverAndSubscribe(ctx); err != nil {
		b.cfg.Logger.Printf("initial discovery: %v", err)
	}
	if b.cfg.RediscoverInterval <= 0 {
		<-ctx.Done()
		return nil
	}
	t := time.NewTicker(b.cfg.RediscoverInterval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
			if err := b.discoverAndSubscribe(ctx); err != nil {
				b.cfg.Logger.Printf("rediscovery: %v", err)
			}
		}
	}
}

func (b *Bridge) bootstrap(ctx context.Context) error {
	aei, err := b.cfg.M2M.EnsureAE(ctx, b.cfg.AEResourceName, b.cfg.AEAppID)
	if err != nil {
		return fmt.Errorf("AE registration: %w", err)
	}
	if aei != "" {
		b.cfg.Logger.Printf("AE registered: rn=%s aei=%s", b.cfg.AEResourceName, aei)
	} else {
		b.cfg.Logger.Printf("AE registered: rn=%s (no aei echoed)", b.cfg.AEResourceName)
	}
	return nil
}

// discoverAndSubscribe walks each rule's container pattern, enumerates
// matching containers under the static prefix, and creates one
// subscription per (rule, container) pair that doesn't already exist.
func (b *Bridge) discoverAndSubscribe(ctx context.Context) error {
	created := 0
	for i, rule := range b.cfg.Rules.Rules {
		prefix := StaticPrefix(rule.Source.ContainerPattern)
		containers, err := b.cfg.M2M.DiscoverContainers(ctx, prefix)
		if err != nil {
			b.cfg.Logger.Printf("discover %q (rule %q): %v", prefix, rule.Name, err)
			continue
		}
		for _, c := range containers {
			ok, captures := MatchContainer(rule.Source.ContainerPattern, c.Path)
			if !ok {
				continue
			}
			subRN := b.subscriptionName(rule.Name, c.Path)
			subInfo, err := b.cfg.M2M.CreateSubscription(ctx, c.Path, subRN, b.cfg.NotifyPublicURL)
			if err != nil {
				b.cfg.Logger.Printf("subscribe %s for %q: %v", c.Path, rule.Name, err)
				continue
			}
			b.mu.Lock()
			if _, exists := b.subs[subInfo.Path]; !exists {
				labels, _ := b.cfg.M2M.GetContainerLabels(ctx, c.Path)
				b.subs[subInfo.Path] = &subscriptionBinding{
					SubPath:      subInfo.Path,
					ContainerRel: c.Path,
					RuleIndex:    i,
					Captures:     captures,
					Labels:       labels,
				}
				b.knownCnt[c.Path] = true
				created++
			}
			b.mu.Unlock()
		}
	}
	if created > 0 {
		b.cfg.Logger.Printf("discovery: %d new subscription(s); total=%d", created, b.subscriptionCount())
	}
	return nil
}

// OnNotification is invoked by NotifyServer for every well-formed
// m2m:sgn body. Resolves the subscription back to its rule + captures,
// evaluates the source conditions, and dispatches.
func (b *Bridge) OnNotification(ctx context.Context, ev NotificationEvent) error {
	b.notifications.Add(1)
	binding := b.findBinding(ev.SubscriptionRef)
	if binding == nil {
		b.skipped.Add(1)
		b.cfg.Logger.Printf("notify: no binding for sur=%q (subs=%d)", ev.SubscriptionRef, b.subscriptionCount())
		return nil
	}
	rule := b.cfg.Rules.Rules[binding.RuleIndex]
	if ev.Resource == nil {
		b.skipped.Add(1)
		return nil
	}
	data := map[string]any{
		"con":    ev.Resource["con"],
		"ri":     ev.Resource["ri"],
		"ty":     ev.Resource["ty"],
		"event":  ev.NetCode,
		"path":   binding.ContainerRel,
		"match":  asAnyMap(binding.Captures),
		"labels": asAnyMap(parseLabels(toAnyArr(binding.Labels))),
	}
	if !EvalSource(rule.Source, data) {
		b.skipped.Add(1)
		return nil
	}
	b.matched.Add(1)
	body, err := RenderBody(rule.Action.Body, data)
	if err != nil {
		b.dispatchErr.Add(1)
		return fmt.Errorf("render %q: %w", rule.Name, err)
	}
	if err := b.cfg.Fanout.Post(ctx, rule.Action.Service, rule.Action.Endpoint, body); err != nil {
		b.dispatchErr.Add(1)
		return fmt.Errorf("dispatch %q -> %s%s: %w", rule.Name, rule.Action.Service, rule.Action.Endpoint, err)
	}
	b.dispatchOK.Add(1)
	b.cfg.Logger.Printf("dispatch ok: rule=%q -> %s%s", rule.Name, rule.Action.Service, rule.Action.Endpoint)
	return nil
}

// --- introspection ---------------------------------------------------

// Stats is the snapshot consumed by /status.
type Stats struct {
	CSE             string                 `json:"cse"`
	CSEBase         string                 `json:"cse_base"`
	AE              string                 `json:"ae"`
	NotifyPublic    string                 `json:"notify_public_url"`
	RulesLoaded     int                    `json:"rules_loaded"`
	Subscriptions   int                    `json:"subscriptions"`
	Notifications   uint64                 `json:"notifications_received"`
	Matched         uint64                 `json:"matched"`
	Skipped         uint64                 `json:"skipped"`
	DispatchOK      uint64                 `json:"dispatch_ok"`
	DispatchErr     uint64                 `json:"dispatch_err"`
	PerService      []ServiceStatsSnapshot `json:"per_service"`
	SubscriptionMap []SubscriptionView     `json:"subscription_map,omitempty"`
}

// SubscriptionView is the per-subscription detail emitted at /status.
type SubscriptionView struct {
	SubscriptionPath string            `json:"sub_path"`
	ContainerPath    string            `json:"container_path"`
	Rule             string            `json:"rule"`
	Captures         map[string]string `json:"captures,omitempty"`
}

// Snapshot collects current state for the status endpoint.
func (b *Bridge) Snapshot(includeSubs bool) Stats {
	b.mu.RLock()
	defer b.mu.RUnlock()
	s := Stats{
		CSE:           b.cfg.M2M.BaseURL(),
		CSEBase:       b.cfg.M2M.CSEBase(),
		AE:            b.cfg.AEResourceName,
		NotifyPublic:  b.cfg.NotifyPublicURL,
		RulesLoaded:   len(b.cfg.Rules.Rules),
		Subscriptions: len(b.subs),
		Notifications: b.notifications.Load(),
		Matched:       b.matched.Load(),
		Skipped:       b.skipped.Load(),
		DispatchOK:    b.dispatchOK.Load(),
		DispatchErr:   b.dispatchErr.Load(),
		PerService:    b.cfg.Fanout.Snapshot(),
	}
	if includeSubs {
		s.SubscriptionMap = make([]SubscriptionView, 0, len(b.subs))
		for path, sb := range b.subs {
			s.SubscriptionMap = append(s.SubscriptionMap, SubscriptionView{
				SubscriptionPath: path,
				ContainerPath:    sb.ContainerRel,
				Rule:             b.cfg.Rules.Rules[sb.RuleIndex].Name,
				Captures:         sb.Captures,
			})
		}
	}
	return s
}

// --- helpers ---------------------------------------------------------

// findBinding tolerates the CSE sending sur as either a full
// hierarchical path or a relative form. We try direct, suffix, and
// prefix-normalised lookups.
func (b *Bridge) findBinding(sur string) *subscriptionBinding {
	b.mu.RLock()
	defer b.mu.RUnlock()
	if sb, ok := b.subs[sur]; ok {
		return sb
	}
	// Tolerate variants: leading "/", missing leading "/", or a trailing "/".
	candidates := []string{
		strings.TrimRight(sur, "/"),
		"/" + strings.TrimLeft(sur, "/"),
		strings.TrimLeft(sur, "/"),
	}
	for _, c := range candidates {
		if sb, ok := b.subs[c]; ok {
			return sb
		}
	}
	// Suffix match: the recorded key ends with sur or vice versa.
	for k, sb := range b.subs {
		if strings.HasSuffix(k, sur) || strings.HasSuffix(sur, k) {
			return sb
		}
	}
	return nil
}

func (b *Bridge) subscriptionName(ruleName, containerPath string) string {
	safe := strings.ReplaceAll(containerPath, "/", "-")
	return fmt.Sprintf("%s-%s-%s", b.cfg.SubscriptionPrefix, ruleName, safe)
}

func (b *Bridge) subscriptionCount() int {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return len(b.subs)
}

func asAnyMap(m map[string]string) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

func toAnyArr(in []string) []any {
	out := make([]any, len(in))
	for i, s := range in {
		out[i] = s
	}
	return out
}

// listen creates a TCP listener honouring ctx for cancellation
// during the bind. Exposed here (rather than the http package) so
// notify.go and status.go can share it.
func listen(ctx context.Context, addr string) (net.Listener, error) {
	var lc net.ListenConfig
	return lc.Listen(ctx, "tcp", addr)
}
