package storage

import (
	"testing"
	"time"
)

func TestStoreRecordAndQuery(t *testing.T) {
	store, err := Open(":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer store.Close()

	now := time.Now().Truncate(time.Minute)
	deltas := []TrafficDelta{
		{
			Process:       "Google Chrome",
			ProcessPath:   "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
			Host:          "www.youtube.com",
			Outbound:      "JP-IEPL-01",
			OutboundGroup: "Proxies",
			OutboundType:  "proxy",
			Rule:          "GEOSITE:youtube",
			UploadBytes:   100_000,
			DownloadBytes: 5_000_000,
			ConnCount:     3,
		},
		{
			Process:       "T3 Code",
			Host:          "github.com",
			Outbound:      "GCP-TW-1",
			OutboundGroup: "Proxies",
			OutboundType:  "self_hosted",
			Rule:          "DOMAIN-SUFFIX:github.com",
			UploadBytes:   50_000,
			DownloadBytes: 2_000_000,
			ConnCount:     2,
		},
		{
			Process:       "Bilibili",
			Host:          "api.bilibili.com",
			Outbound:      "DIRECT",
			OutboundType:  "direct",
			Rule:          "GEOIP:CN",
			UploadBytes:   20_000,
			DownloadBytes: 1_000_000,
			ConnCount:     1,
		},
	}
	unattr := UnattributedDelta{
		TotalUp:        180_000,
		TotalDown:      8_200_000,
		AttributedUp:   170_000,
		AttributedDown: 8_000_000,
		UnattrUp:       10_000,
		UnattrDown:     200_000,
	}

	if err := store.RecordBatch(now, deltas, unattr); err != nil {
		t.Fatalf("record batch: %v", err)
	}

	f := QueryFilter{
		From: now.Add(-time.Hour),
		To:   now.Add(time.Hour),
	}
	sum, err := store.QuerySummary(f)
	if err != nil {
		t.Fatalf("summary: %v", err)
	}
	if sum.TotalBytes != 8_170_000 {
		t.Fatalf("expected total 8170000, got %d", sum.TotalBytes)
	}
	if sum.AirportBytes != 5_100_000 {
		t.Fatalf("expected airport 5100000, got %d", sum.AirportBytes)
	}
	if sum.SelfHostedBytes != 2_050_000 {
		t.Fatalf("expected self_hosted 2050000, got %d", sum.SelfHostedBytes)
	}
	if sum.DirectBytes != 1_020_000 {
		t.Fatalf("expected direct 1020000, got %d", sum.DirectBytes)
	}
	if sum.CoveragePct < 95 || sum.CoveragePct > 99 {
		t.Fatalf("unexpected coverage pct: %.2f", sum.CoveragePct)
	}

	// Filter only airport traffic
	fProxy := f
	fProxy.OutboundType = "proxy"
	items, _, err := store.QueryRanking(fProxy, "process", 10)
	if err != nil {
		t.Fatalf("ranking: %v", err)
	}
	if len(items) != 1 || items[0].Key != "Google Chrome" {
		t.Fatalf("expected only Google Chrome for proxy filter, got %+v", items)
	}

	// Timeline
	pts, err := store.QueryTimeline(f, "hour")
	if err != nil {
		t.Fatalf("timeline: %v", err)
	}
	if len(pts) != 1 || pts[0].TotalBytes != 8_170_000 {
		t.Fatalf("unexpected timeline: %+v", pts)
	}
}
