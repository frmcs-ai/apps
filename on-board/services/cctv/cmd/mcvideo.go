// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// mcvideo.go — mission-critical video QoS for CCTV streams. When a
// CCTV U-plane session comes up, the publisher invokes the 5G core AF
// (TS 23.281 MCVideo) via the shared mcqos profile so the video RTP
// stream rides an MC video dedicated flow (5QI 67, GBR, pre-emption-
// capable ARP — TS 23.501 Table 5.7.4-1). Session closure releases
// it. Disabled unless -cctv-af-url is set; SUPI binding is per-UE
// (this on-board UE), so a single flag suffices.
package main

import (
	"context"
	"flag"
	"time"

	"github.com/makemytechnology/mmt-mcx/mcqos"
)

var (
	afURL = flag.String("cctv-af-url", "",
		"5G core AF northbound base URL. Empty = MC video QoS disabled.")
	afSupi = flag.String("cctv-af-supi", "",
		"SUPI of this on-board UE for the MCVideo QoS app session")
	afDNN     = flag.String("cctv-af-dnn", "frmcs", "DNN for the MCVideo QoS session")
	afMCID    = flag.String("cctv-af-mcvideo-id", "", "MCVideo service ID (defaults to the app static ID)")
	afResPrio = flag.String("cctv-af-resprio", "PRIO_12", "ReservPriority for the MCVideo session (TS 29.514 §5.6.3.4)")
	afBw      = flag.String("cctv-af-bw", "4 Mbps", "MCVideo media bandwidth (marBwUl/Dl)")
)

// qos is the process-wide MC QoS client — nil when -cctv-af-url empty.
var qos *mcqos.Client

// initMCVideo builds the client from flags (nil when disabled).
func initMCVideo() {
	if *afURL != "" && *afSupi != "" {
		qos = mcqos.NewClient(*afURL, 5*time.Second)
	}
}

// invokeMCVideoQoS requests an MC video flow for a UE-side media
// endpoint (this on-board UE's IP). The whole-UE-IP filter covers the
// uplink CCTV stream (the SMF mirrors the description for both
// directions). Returns the AF session id ("" when disabled/failed —
// the stream still publishes on the default flow).
func invokeMCVideoQoS(logf func(string, ...any), ueIP string) string {
	if qos == nil {
		return ""
	}
	mcid := *afMCID
	if mcid == "" {
		mcid = *afSupi
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	id, err := qos.Invoke(ctx, mcqos.Request{
		Service:  mcqos.MCVideo,
		NotifURI: "http://" + ueIP + "/cctv-af-notify",
		AfAppID:  "frmcs-cctv",
		Supi:     *afSupi,
		Dnn:      *afDNN,
		McID:     mcid,
		ResPrio:  *afResPrio,
		MarBwUl:  *afBw,
		MarBwDl:  *afBw,
		Flows:    []mcqos.Flow{{Proto: 17, Dst: ueIP + "/32"}},
	})
	if err != nil {
		logf("cctv: MC video QoS invoke failed: %v", err)
		return ""
	}
	logf("cctv: MC video QoS invoked (5QI 67) afSession=%s", id)
	return id
}

// releaseMCVideoQoS tears the MCVideo app session down at closure.
func releaseMCVideoQoS(logf func(string, ...any), id string) {
	if qos == nil || id == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := qos.Release(ctx, id); err != nil {
		logf("cctv: MC video QoS release failed: %v", err)
		return
	}
	logf("cctv: MC video QoS released afSession=%s", id)
}
