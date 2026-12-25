package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestParseFlClashConfigFile(t *testing.T) {
	dir := t.TempDir()

	// Case 1: Disabled controller
	p1 := filepath.Join(dir, "disabled.yaml")
	_ = os.WriteFile(p1, []byte("external-controller: \"\"\nsecret: \"\"\nfind-process-mode: always\n"), 0o600)
	res1 := ParseFlClashConfigFile(p1)
	if res1.Ready || res1.Status != DiscoveryDisabled {
		t.Fatalf("expected disabled, got %+v", res1)
	}

	// Case 2: Enabled but empty secret
	p2 := filepath.Join(dir, "nosecret.yaml")
	_ = os.WriteFile(p2, []byte("external-controller: \"127.0.0.1:9090\"\nsecret: \"\"\n"), 0o600)
	res2 := ParseFlClashConfigFile(p2)
	if res2.Ready || res2.Status != DiscoveryMissingSecret {
		t.Fatalf("expected missing_secret, got %+v", res2)
	}

	// Case 3: Ready with :9090 normalization
	p3 := filepath.Join(dir, "ready.yaml")
	_ = os.WriteFile(p3, []byte("external-controller: \":9090\"\nsecret: \"s3cr3t\"\nfind-process-mode: always\n"), 0o600)
	res3 := ParseFlClashConfigFile(p3)
	if !res3.Ready || res3.Status != DiscoveryReady || res3.ControllerAddr != "127.0.0.1:9090" || res3.Secret != "s3cr3t" {
		t.Fatalf("expected ready with normalized addr, got %+v", res3)
	}
}

func TestParseSharedPreferencesJSON(t *testing.T) {
	raw := []byte(`{"flutter.config":"{\"patchClashConfig\":{\"external-controller\":\"127.0.0.1:9090\",\"secret\":\"my-secret-token\",\"find-process-mode\":\"always\"}}"}`)
	res, ok := ParseSharedPreferencesJSON(raw, "/fake/shared_preferences.json")
	if !ok {
		t.Fatalf("expected ok=true")
	}
	if !res.Ready || res.Status != DiscoveryReady || res.ControllerAddr != "127.0.0.1:9090" || res.Secret != "my-secret-token" {
		t.Fatalf("unexpected result: %+v", res)
	}
}
