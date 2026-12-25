package storage

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

// Store persists and queries aggregated traffic telemetry in SQLite.
type Store struct {
	db *sql.DB
}

// TrafficDelta represents an incremental byte count for a single dimension tuple.
type TrafficDelta struct {
	Process       string
	ProcessPath   string
	Host          string
	Outbound      string
	OutboundGroup string
	OutboundType  string // "proxy", "self_hosted", "direct", "reject"
	Rule          string
	UploadBytes   int64
	DownloadBytes int64
	ConnCount     int64
}

// UnattributedDelta tracks global vs attributed deltas per flush.
type UnattributedDelta struct {
	TotalUp        int64
	TotalDown      int64
	AttributedUp   int64
	AttributedDown int64
	UnattrUp       int64
	UnattrDown     int64
}

// QueryFilter scopes analytics queries by time range and optional outbound/process/host filters.
type QueryFilter struct {
	From         time.Time
	To           time.Time
	OutboundType string // "", "all", "proxy_all", "proxy", "self_hosted", "direct", "reject"
	Outbound     string // exact outbound node name
	Process      string // exact process filter
	Host         string // substring or exact host filter
	Search       string // free text search across process/host/outbound
}

// Summary contains headline totals for a time window.
type Summary struct {
	FromUnix         int64   `json:"from_unix"`
	ToUnix           int64   `json:"to_unix"`
	UploadBytes      int64   `json:"upload_bytes"`
	DownloadBytes    int64   `json:"download_bytes"`
	TotalBytes       int64   `json:"total_bytes"`
	ProxyBytes       int64   `json:"proxy_bytes"`       // airport + self-hosted
	AirportBytes     int64   `json:"airport_bytes"`     // third-party proxy nodes
	SelfHostedBytes  int64   `json:"self_hosted_bytes"` // user's self-hosted nodes
	DirectBytes      int64   `json:"direct_bytes"`
	RejectBytes      int64   `json:"reject_bytes"`
	UnattributedUp   int64   `json:"unattributed_up"`
	UnattributedDown int64   `json:"unattributed_down"`
	CoveragePct      float64 `json:"coverage_pct"`
	ProcessCount     int     `json:"process_count"`
	HostCount        int     `json:"host_count"`
	ConnCount        int64   `json:"conn_count"`
}

// RankItem represents one row in a Top-N ranking table.
type RankItem struct {
	Key           string   `json:"key"`
	Subtitle      string   `json:"subtitle,omitempty"`
	OutboundType  string   `json:"outbound_type,omitempty"`
	UploadBytes   int64    `json:"upload_bytes"`
	DownloadBytes int64    `json:"download_bytes"`
	TotalBytes    int64    `json:"total_bytes"`
	SharePct      float64  `json:"share_pct"`
	ConnCount     int64    `json:"conn_count"`
	TopTags       []string `json:"top_tags,omitempty"`
}

// TimelinePoint represents one time bucket in a trend chart.
type TimelinePoint struct {
	BucketUnix    int64 `json:"bucket_unix"`
	UploadBytes   int64 `json:"upload_bytes"`
	DownloadBytes int64 `json:"download_bytes"`
	ProxyBytes    int64 `json:"proxy_bytes"`
	DirectBytes   int64 `json:"direct_bytes"`
	TotalBytes    int64 `json:"total_bytes"`
}

// OutboundOption lists an observed outbound node for UI filtering.
type OutboundOption struct {
	Name         string `json:"name"`
	OutboundType string `json:"outbound_type"`
	TotalBytes   int64  `json:"total_bytes"`
}

// Open initializes the SQLite database with WAL mode and schema migrations.
func Open(dbPath string) (*Store, error) {
	if dbPath != ":memory:" {
		if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
			return nil, err
		}
	}
	dsn := dbPath
	if dbPath != ":memory:" {
		dsn = dbPath + "?_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=busy_timeout(5000)"
	}
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)

	s := &Store{db: db}
	if err := s.migrate(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

func (s *Store) migrate() error {
	const schema = `
CREATE TABLE IF NOT EXISTS traffic_hourly (
	bucket_hour    INTEGER NOT NULL,
	process        TEXT    NOT NULL,
	process_path   TEXT    NOT NULL DEFAULT '',
	host           TEXT    NOT NULL,
	outbound       TEXT    NOT NULL,
	outbound_group TEXT    NOT NULL DEFAULT '',
	outbound_type  TEXT    NOT NULL DEFAULT 'proxy',
	rule           TEXT    NOT NULL DEFAULT '',
	upload_bytes   INTEGER NOT NULL DEFAULT 0,
	download_bytes INTEGER NOT NULL DEFAULT 0,
	conn_count     INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (bucket_hour, process, host, outbound, outbound_group, rule)
);

CREATE INDEX IF NOT EXISTS idx_hourly_time ON traffic_hourly (bucket_hour);
CREATE INDEX IF NOT EXISTS idx_hourly_process ON traffic_hourly (process, bucket_hour);
CREATE INDEX IF NOT EXISTS idx_hourly_host ON traffic_hourly (host, bucket_hour);
CREATE INDEX IF NOT EXISTS idx_hourly_outbound ON traffic_hourly (outbound, outbound_type, bucket_hour);

CREATE TABLE IF NOT EXISTS traffic_minute (
	bucket_minute  INTEGER NOT NULL,
	process        TEXT    NOT NULL,
	host           TEXT    NOT NULL,
	outbound       TEXT    NOT NULL,
	outbound_group TEXT    NOT NULL DEFAULT '',
	outbound_type  TEXT    NOT NULL DEFAULT 'proxy',
	upload_bytes   INTEGER NOT NULL DEFAULT 0,
	download_bytes INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (bucket_minute, process, host, outbound)
);

CREATE INDEX IF NOT EXISTS idx_minute_time ON traffic_minute (bucket_minute);

CREATE TABLE IF NOT EXISTS unattributed_hourly (
	bucket_hour      INTEGER PRIMARY KEY,
	total_up         INTEGER NOT NULL DEFAULT 0,
	total_down       INTEGER NOT NULL DEFAULT 0,
	attributed_up    INTEGER NOT NULL DEFAULT 0,
	attributed_down  INTEGER NOT NULL DEFAULT 0,
	unattr_up        INTEGER NOT NULL DEFAULT 0,
	unattr_down      INTEGER NOT NULL DEFAULT 0
);
`
	_, err := s.db.Exec(schema)
	return err
}

// RecordBatch writes a batch of incremental traffic records into hourly and minute tables.
func (s *Store) RecordBatch(ts time.Time, deltas []TrafficDelta, unattr UnattributedDelta) error {
	if len(deltas) == 0 && unattr.TotalUp == 0 && unattr.TotalDown == 0 && unattr.UnattrUp == 0 && unattr.UnattrDown == 0 {
		return nil
	}
	bucketHour := ts.Truncate(time.Hour).Unix()
	bucketMin := ts.Truncate(time.Minute).Unix()

	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() {
		_ = tx.Rollback()
	}()

	if len(deltas) > 0 {
		hourlyStmt, err := tx.Prepare(`
INSERT INTO traffic_hourly (
	bucket_hour, process, process_path, host, outbound, outbound_group, outbound_type, rule,
	upload_bytes, download_bytes, conn_count
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(bucket_hour, process, host, outbound, outbound_group, rule) DO UPDATE SET
	upload_bytes   = upload_bytes + excluded.upload_bytes,
	download_bytes = download_bytes + excluded.download_bytes,
	conn_count     = conn_count + excluded.conn_count,
	outbound_type  = excluded.outbound_type,
	process_path   = CASE WHEN excluded.process_path != '' THEN excluded.process_path ELSE process_path END
`)
		if err != nil {
			return err
		}
		defer hourlyStmt.Close()

		minuteStmt, err := tx.Prepare(`
INSERT INTO traffic_minute (
	bucket_minute, process, host, outbound, outbound_group, outbound_type,
	upload_bytes, download_bytes
) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(bucket_minute, process, host, outbound) DO UPDATE SET
	upload_bytes   = upload_bytes + excluded.upload_bytes,
	download_bytes = download_bytes + excluded.download_bytes,
	outbound_group = excluded.outbound_group,
	outbound_type  = excluded.outbound_type
`)
		if err != nil {
			return err
		}
		defer minuteStmt.Close()

		for _, d := range deltas {
			if d.UploadBytes == 0 && d.DownloadBytes == 0 && d.ConnCount == 0 {
				continue
			}
			proc := d.Process
			if proc == "" {
				proc = "(unknown)"
			}
			host := d.Host
			if host == "" {
				host = "(direct-ip)"
			}
			outbound := d.Outbound
			if outbound == "" {
				outbound = "DIRECT"
			}
			outType := d.OutboundType
			if outType == "" {
				outType = "proxy"
			}
			if _, err := hourlyStmt.Exec(
				bucketHour, proc, d.ProcessPath, host, outbound, d.OutboundGroup, outType, d.Rule,
				d.UploadBytes, d.DownloadBytes, d.ConnCount,
			); err != nil {
				return err
			}
			if d.UploadBytes > 0 || d.DownloadBytes > 0 {
				if _, err := minuteStmt.Exec(
					bucketMin, proc, host, outbound, d.OutboundGroup, outType,
					d.UploadBytes, d.DownloadBytes,
				); err != nil {
					return err
				}
			}
		}
	}

	if unattr.TotalUp > 0 || unattr.TotalDown > 0 || unattr.AttributedUp > 0 || unattr.AttributedDown > 0 {
		if _, err := tx.Exec(`
INSERT INTO unattributed_hourly (
	bucket_hour, total_up, total_down, attributed_up, attributed_down, unattr_up, unattr_down
) VALUES (?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(bucket_hour) DO UPDATE SET
	total_up        = total_up + excluded.total_up,
	total_down      = total_down + excluded.total_down,
	attributed_up   = attributed_up + excluded.attributed_up,
	attributed_down = attributed_down + excluded.attributed_down,
	unattr_up       = unattr_up + excluded.unattr_up,
	unattr_down     = unattr_down + excluded.unattr_down
`, bucketHour, unattr.TotalUp, unattr.TotalDown, unattr.AttributedUp, unattr.AttributedDown, unattr.UnattrUp, unattr.UnattrDown); err != nil {
			return err
		}
	}

	return tx.Commit()
}

// Prune removes expired minute-level data (>72h) and old hourly data (>retentionDays).
func (s *Store) Prune(now time.Time, retentionDays int) error {
	minCutoff := now.Add(-72 * time.Hour).Unix()
	if _, err := s.db.Exec(`DELETE FROM traffic_minute WHERE bucket_minute < ?`, minCutoff); err != nil {
		return err
	}
	if retentionDays > 0 {
		hourCutoff := now.Add(-time.Duration(retentionDays) * 24 * time.Hour).Unix()
		if _, err := s.db.Exec(`DELETE FROM traffic_hourly WHERE bucket_hour < ?`, hourCutoff); err != nil {
			return err
		}
		if _, err := s.db.Exec(`DELETE FROM unattributed_hourly WHERE bucket_hour < ?`, hourCutoff); err != nil {
			return err
		}
	}
	return nil
}

func buildWhere(f QueryFilter, timeCol string, fromUnix, toUnix int64) (string, []any) {
	conds := []string{timeCol + " >= ?", timeCol + " < ?"}
	args := []any{fromUnix, toUnix}

	switch f.OutboundType {
	case "", "all":
	case "proxy_all":
		conds = append(conds, "outbound_type IN ('proxy', 'self_hosted')")
	case "proxy", "self_hosted", "direct", "reject":
		conds = append(conds, "outbound_type = ?")
		args = append(args, f.OutboundType)
	}
	if f.Outbound != "" {
		conds = append(conds, "outbound = ?")
		args = append(args, f.Outbound)
	}
	if f.Process != "" {
		conds = append(conds, "process = ?")
		args = append(args, f.Process)
	}
	if f.Host != "" {
		conds = append(conds, "host = ?")
		args = append(args, f.Host)
	}
	if q := strings.TrimSpace(f.Search); q != "" {
		like := "%" + q + "%"
		conds = append(conds, "(process LIKE ? OR host LIKE ? OR outbound LIKE ? OR outbound_group LIKE ?)")
		args = append(args, like, like, like, like)
	}
	return strings.Join(conds, " AND "), args
}

func useMinuteTable(f QueryFilter) bool {
	if f.To.IsZero() || f.From.IsZero() {
		return false
	}
	span := f.To.Sub(f.From)
	return span <= 48*time.Hour && time.Since(f.From) <= 70*time.Hour
}

func rangeBounds(f QueryFilter) (time.Time, time.Time) {
	to := f.To
	if to.IsZero() {
		to = time.Now().Add(time.Minute)
	}
	from := f.From
	if from.IsZero() {
		now := time.Now()
		from = time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	}
	return from, to
}

// QuerySummary returns aggregated totals and proxy/direct breakdown.
func (s *Store) QuerySummary(f QueryFilter) (Summary, error) {
	from, to := rangeBounds(f)
	out := Summary{FromUnix: from.Unix(), ToUnix: to.Unix()}

	table := "traffic_hourly"
	timeCol := "bucket_hour"
	fromU := from.Truncate(time.Hour).Unix()
	toU := to.Unix()
	if to.After(to.Truncate(time.Hour)) {
		toU = to.Truncate(time.Hour).Add(time.Hour).Unix()
	}
	hasConnCol := true
	if useMinuteTable(f) {
		table = "traffic_minute"
		timeCol = "bucket_minute"
		fromU = from.Truncate(time.Minute).Unix()
		toU = to.Truncate(time.Minute).Add(time.Minute).Unix()
		hasConnCol = false
	}

	where, args := buildWhere(f, timeCol, fromU, toU)
	connExpr := "COALESCE(SUM(conn_count), 0)"
	if !hasConnCol {
		connExpr = "0"
	}

	q := fmt.Sprintf(`
SELECT
	COALESCE(SUM(upload_bytes), 0),
	COALESCE(SUM(download_bytes), 0),
	COALESCE(SUM(CASE WHEN outbound_type = 'proxy' THEN upload_bytes + download_bytes ELSE 0 END), 0),
	COALESCE(SUM(CASE WHEN outbound_type = 'self_hosted' THEN upload_bytes + download_bytes ELSE 0 END), 0),
	COALESCE(SUM(CASE WHEN outbound_type = 'direct' THEN upload_bytes + download_bytes ELSE 0 END), 0),
	COALESCE(SUM(CASE WHEN outbound_type = 'reject' THEN upload_bytes + download_bytes ELSE 0 END), 0),
	COUNT(DISTINCT process),
	COUNT(DISTINCT host),
	%s
FROM %s WHERE %s`, connExpr, table, where)

	if err := s.db.QueryRow(q, args...).Scan(
		&out.UploadBytes,
		&out.DownloadBytes,
		&out.AirportBytes,
		&out.SelfHostedBytes,
		&out.DirectBytes,
		&out.RejectBytes,
		&out.ProcessCount,
		&out.HostCount,
		&out.ConnCount,
	); err != nil {
		return out, err
	}
	out.TotalBytes = out.UploadBytes + out.DownloadBytes
	out.ProxyBytes = out.AirportBytes + out.SelfHostedBytes

	if !hasConnCol {
		hWhere, hArgs := buildWhere(f, "bucket_hour", from.Truncate(time.Hour).Unix(), to.Truncate(time.Hour).Add(time.Hour).Unix())
		_ = s.db.QueryRow("SELECT COALESCE(SUM(conn_count), 0) FROM traffic_hourly WHERE "+hWhere, hArgs...).Scan(&out.ConnCount)
	}

	var totUp, totDown, attrUp, attrDown int64
	_ = s.db.QueryRow(`
SELECT
	COALESCE(SUM(total_up), 0),
	COALESCE(SUM(total_down), 0),
	COALESCE(SUM(attributed_up), 0),
	COALESCE(SUM(attributed_down), 0),
	COALESCE(SUM(unattr_up), 0),
	COALESCE(SUM(unattr_down), 0)
FROM unattributed_hourly WHERE bucket_hour >= ? AND bucket_hour < ?`,
		from.Truncate(time.Hour).Unix(),
		to.Truncate(time.Hour).Add(time.Hour).Unix(),
	).Scan(&totUp, &totDown, &attrUp, &attrDown, &out.UnattributedUp, &out.UnattributedDown)

	grandTotal := totUp + totDown
	if grandTotal > 0 {
		pct := float64(attrUp+attrDown) / float64(grandTotal) * 100
		if pct > 100 {
			pct = 100
		}
		out.CoveragePct = pct
	} else {
		out.CoveragePct = 100
	}
	return out, nil
}

// QueryRanking returns Top-N rows grouped by "process", "host", "outbound", or "outbound_group".
func (s *Store) QueryRanking(f QueryFilter, groupBy string, limit int) ([]RankItem, int64, error) {
	if limit <= 0 || limit > 500 {
		limit = 50
	}
	from, to := rangeBounds(f)
	table := "traffic_hourly"
	timeCol := "bucket_hour"
	fromU := from.Truncate(time.Hour).Unix()
	toU := to.Truncate(time.Hour).Add(time.Hour).Unix()
	connExpr := "COALESCE(SUM(conn_count), 0)"
	if useMinuteTable(f) {
		table = "traffic_minute"
		timeCol = "bucket_minute"
		fromU = from.Truncate(time.Minute).Unix()
		toU = to.Truncate(time.Minute).Add(time.Minute).Unix()
		connExpr = "0"
	}

	var keyExpr, subExpr, typeExpr string
	switch groupBy {
	case "host":
		keyExpr = "host"
		subExpr = "GROUP_CONCAT(DISTINCT process)"
		typeExpr = "MIN(outbound_type)"
	case "outbound":
		keyExpr = "outbound"
		subExpr = "GROUP_CONCAT(DISTINCT outbound_group)"
		typeExpr = "MIN(outbound_type)"
	case "outbound_group":
		keyExpr = "CASE WHEN outbound_group = '' THEN outbound ELSE outbound_group END"
		subExpr = "GROUP_CONCAT(DISTINCT outbound)"
		typeExpr = "MIN(outbound_type)"
	default:
		groupBy = "process"
		keyExpr = "process"
		if table == "traffic_hourly" {
			subExpr = "MAX(process_path)"
		} else {
			subExpr = "GROUP_CONCAT(DISTINCT outbound)"
		}
		typeExpr = "MIN(outbound_type)"
	}

	where, args := buildWhere(f, timeCol, fromU, toU)

	var grandTotal int64
	if err := s.db.QueryRow(
		fmt.Sprintf("SELECT COALESCE(SUM(upload_bytes + download_bytes), 0) FROM %s WHERE %s", table, where),
		args...,
	).Scan(&grandTotal); err != nil {
		return nil, 0, err
	}

	q := fmt.Sprintf(`
SELECT
	%s AS k,
	COALESCE(%s, '') AS sub,
	COALESCE(%s, 'proxy') AS otype,
	COALESCE(SUM(upload_bytes), 0) AS up_b,
	COALESCE(SUM(download_bytes), 0) AS down_b,
	COALESCE(SUM(upload_bytes + download_bytes), 0) AS tot_b,
	%s AS cnt
FROM %s
WHERE %s
GROUP BY k
HAVING tot_b > 0
ORDER BY tot_b DESC
LIMIT ?`, keyExpr, subExpr, typeExpr, connExpr, table, where)

	rows, err := s.db.Query(q, append(args, limit)...)
	if err != nil {
		return nil, grandTotal, err
	}
	defer rows.Close()

	var items []RankItem
	for rows.Next() {
		var it RankItem
		var sub string
		if err := rows.Scan(&it.Key, &sub, &it.OutboundType, &it.UploadBytes, &it.DownloadBytes, &it.TotalBytes, &it.ConnCount); err != nil {
			return nil, grandTotal, err
		}
		if groupBy == "process" && table == "traffic_hourly" {
			it.Subtitle = sub
		} else if sub != "" {
			parts := strings.Split(sub, ",")
			if len(parts) > 3 {
				parts = parts[:3]
			}
			it.TopTags = parts
		}
		if grandTotal > 0 {
			it.SharePct = float64(it.TotalBytes) / float64(grandTotal) * 100
		}
		items = append(items, it)
	}
	return items, grandTotal, rows.Err()
}

// QueryTimeline returns time-bucketed traffic series for charting.
func (s *Store) QueryTimeline(f QueryFilter, granularity string) ([]TimelinePoint, error) {
	from, to := rangeBounds(f)
	span := to.Sub(from)

	if granularity == "" || granularity == "auto" {
		switch {
		case span <= 6*time.Hour && useMinuteTable(f):
			granularity = "5m"
		case span <= 24*time.Hour && useMinuteTable(f):
			granularity = "30m"
		case span <= 7*24*time.Hour:
			granularity = "hour"
		default:
			granularity = "day"
		}
	}

	var table, timeCol, bucketExpr string
	var fromU, toU int64

	switch granularity {
	case "minute", "1m":
		table, timeCol = "traffic_minute", "bucket_minute"
		bucketExpr = "bucket_minute"
		fromU = from.Truncate(time.Minute).Unix()
		toU = to.Truncate(time.Minute).Add(time.Minute).Unix()
	case "5m":
		table, timeCol = "traffic_minute", "bucket_minute"
		bucketExpr = "(bucket_minute / 300) * 300"
		fromU = from.Truncate(5 * time.Minute).Unix()
		toU = to.Truncate(5 * time.Minute).Add(5 * time.Minute).Unix()
	case "30m":
		table, timeCol = "traffic_minute", "bucket_minute"
		bucketExpr = "(bucket_minute / 1800) * 1800"
		fromU = from.Truncate(30 * time.Minute).Unix()
		toU = to.Truncate(30 * time.Minute).Add(30 * time.Minute).Unix()
	case "day":
		table, timeCol = "traffic_hourly", "bucket_hour"
		_, offset := from.Zone()
		bucketExpr = fmt.Sprintf("((bucket_hour + %d) / 86400) * 86400 - %d", offset, offset)
		fromU = from.Truncate(time.Hour).Unix()
		toU = to.Truncate(time.Hour).Add(time.Hour).Unix()
	default: // "hour"
		table, timeCol = "traffic_hourly", "bucket_hour"
		bucketExpr = "bucket_hour"
		fromU = from.Truncate(time.Hour).Unix()
		toU = to.Truncate(time.Hour).Add(time.Hour).Unix()
	}

	where, args := buildWhere(f, timeCol, fromU, toU)
	q := fmt.Sprintf(`
SELECT
	%s AS b,
	COALESCE(SUM(upload_bytes), 0),
	COALESCE(SUM(download_bytes), 0),
	COALESCE(SUM(CASE WHEN outbound_type IN ('proxy', 'self_hosted') THEN upload_bytes + download_bytes ELSE 0 END), 0),
	COALESCE(SUM(CASE WHEN outbound_type = 'direct' THEN upload_bytes + download_bytes ELSE 0 END), 0)
FROM %s
WHERE %s
GROUP BY b
ORDER BY b ASC`, bucketExpr, table, where)

	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var pts []TimelinePoint
	for rows.Next() {
		var p TimelinePoint
		if err := rows.Scan(&p.BucketUnix, &p.UploadBytes, &p.DownloadBytes, &p.ProxyBytes, &p.DirectBytes); err != nil {
			return nil, err
		}
		p.TotalBytes = p.UploadBytes + p.DownloadBytes
		pts = append(pts, p)
	}
	return pts, rows.Err()
}

// ListOutbounds returns observed outbound nodes ordered by traffic volume.
func (s *Store) ListOutbounds(f QueryFilter) ([]OutboundOption, error) {
	from, to := rangeBounds(f)
	fromU := from.Truncate(time.Hour).Unix()
	toU := to.Truncate(time.Hour).Add(time.Hour).Unix()

	rows, err := s.db.Query(`
SELECT outbound, MIN(outbound_type), COALESCE(SUM(upload_bytes + download_bytes), 0) AS tot
FROM traffic_hourly
WHERE bucket_hour >= ? AND bucket_hour < ?
GROUP BY outbound
HAVING tot > 0
ORDER BY tot DESC
LIMIT 60`, fromU, toU)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var list []OutboundOption
	for rows.Next() {
		var o OutboundOption
		if err := rows.Scan(&o.Name, &o.OutboundType, &o.TotalBytes); err != nil {
			return nil, err
		}
		list = append(list, o)
	}
	return list, rows.Err()
}
