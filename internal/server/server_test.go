package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Duzc01/flclash-traffic-monitor/internal/collector"
	"github.com/Duzc01/flclash-traffic-monitor/internal/config"
	"github.com/Duzc01/flclash-traffic-monitor/internal/storage"
)

func TestServerEndpoints(t *testing.T) {
	cfgMgr, err := config.NewManager(t.TempDir())
	if err != nil {
		t.Fatalf("cfg: %v", err)
	}
	store, err := storage.Open(":memory:")
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	defer store.Close()

	now := time.Now().Truncate(time.Minute)
	_ = store.RecordBatch(now, []storage.TrafficDelta{
		{
			Process:       "Codex",
			Host:          "api.openai.com",
			Outbound:      "JP-IEPL-01",
			OutboundGroup: "OpenAI",
			OutboundType:  "proxy",
			UploadBytes:   12_345,
			DownloadBytes: 678_901,
			ConnCount:     4,
		},
	}, storage.UnattributedDelta{})

	coll := collector.New(cfgMgr, store)
	srv := New("test", cfgMgr, store, coll)
	h := srv.Handler()

	// Test HTML endpoints
	for _, p := range []string{"/", "/popover", "/style.css", "/app.js", "/popover.js"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, p, nil))
		if rec.Code != http.StatusOK || rec.Body.Len() == 0 {
			t.Fatalf("GET %s expected 200 non-empty, got %d len=%d", p, rec.Code, rec.Body.Len())
		}
	}

	// Test /api/ranking
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/ranking?preset=today&group_by=process", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/ranking got %d", rec.Code)
	}
	var body struct {
		Items []storage.RankItem `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode json: %v", err)
	}
	if len(body.Items) != 1 || body.Items[0].Key != "Codex" {
		t.Fatalf("unexpected ranking items: %+v", body.Items)
	}

	// Test /api/drilldown
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/drilldown?preset=today&dim=process&value=Codex&sub_dim=host", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/drilldown got %d", rec.Code)
	}
}
