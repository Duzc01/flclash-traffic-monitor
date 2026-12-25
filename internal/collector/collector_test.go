package collector

import (
	"testing"
	"time"

	"github.com/Duzc01/flclash-traffic-monitor/internal/config"
	"github.com/Duzc01/flclash-traffic-monitor/internal/storage"
)

func TestCollectorDeltaAndCoreRestart(t *testing.T) {
	cfgMgr, err := config.NewManager(t.TempDir())
	if err != nil {
		t.Fatalf("cfg: %v", err)
	}
	store, err := storage.Open(":memory:")
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	defer store.Close()

	c := New(cfgMgr, store)
	base := time.Now().Truncate(time.Minute)

	// Snapshot 1: initial baseline (existing connection already transferred 1MB before monitor started)
	c.ProcessSnapshot(base, &MihomoSnapshot{
		UploadTotal:   100_000,
		DownloadTotal: 1_000_000,
		Connections: []MihomoConn{
			{
				ID:       "c1",
				Upload:   100_000,
				Download: 1_000_000,
				Chains:   []string{"JP-IEPL-1", "Proxies"},
				Metadata: MihomoMetadata{Process: "Chrome", Host: "youtube.com"},
			},
		},
	})

	// Snapshot 2: +200KB down on c1, plus a brand-new connection c2 (+50KB down),
	// plus 10KB from a short-lived connection that already closed between polls.
	c.ProcessSnapshot(base.Add(time.Second), &MihomoSnapshot{
		UploadTotal:   120_000,
		DownloadTotal: 1_260_000,
		Connections: []MihomoConn{
			{
				ID:       "c1",
				Upload:   110_000,
				Download: 1_200_000,
				Chains:   []string{"JP-IEPL-1", "Proxies"},
				Metadata: MihomoMetadata{Process: "Chrome", Host: "youtube.com"},
			},
			{
				ID:       "c2",
				Upload:   5_000,
				Download: 50_000,
				Chains:   []string{"GCP-TW-1", "Proxies"},
				Metadata: MihomoMetadata{Process: "Cursor", Host: "api.github.com"},
			},
		},
	})

	// Snapshot 3: simulate FlClash core restart (counters drop back near zero)
	c.ProcessSnapshot(base.Add(2*time.Second), &MihomoSnapshot{
		UploadTotal:   1_000,
		DownloadTotal: 20_000,
		Connections: []MihomoConn{
			{
				ID:       "c3",
				Upload:   1_000,
				Download: 20_000,
				Chains:   []string{"DIRECT"},
				Metadata: MihomoMetadata{Process: "Safari", Host: "baidu.com"},
			},
		},
	})

	if err := c.Flush(base.Add(2 * time.Second)); err != nil {
		t.Fatalf("flush: %v", err)
	}

	sum, err := store.QuerySummary(storage.QueryFilter{
		From: base.Add(-time.Hour),
		To:   base.Add(time.Hour),
	})
	if err != nil {
		t.Fatalf("summary: %v", err)
	}

	// Expected attributed download: 200k (c1 delta) + 50k (c2) + 20k (c3) = 270k
	if sum.DownloadBytes != 270_000 {
		t.Fatalf("expected download 270000, got %d", sum.DownloadBytes)
	}
	// Expected unattributed download: 10k from snapshot 2
	if sum.UnattributedDown != 10_000 {
		t.Fatalf("expected unattributed download 10000, got %d", sum.UnattributedDown)
	}
	if sum.AirportBytes != 210_000 {
		t.Fatalf("expected airport bytes 210000, got %d", sum.AirportBytes)
	}
	if sum.SelfHostedBytes != 55_000 {
		t.Fatalf("expected self_hosted bytes 55000, got %d", sum.SelfHostedBytes)
	}
	if sum.DirectBytes != 21_000 {
		t.Fatalf("expected direct bytes 21000, got %d", sum.DirectBytes)
	}
}
