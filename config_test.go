package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// The defaults plus the two mandatory settings must form a valid config.
func TestDefaultConfigValid(t *testing.T) {
	c := defaultConfig()
	c.Callsign, c.AuthKey = "OE9SAU-AC", "x"
	if err := c.validate(); err != nil {
		t.Fatal(err)
	}
}

// The example config shipped in deploy/ must load and validate.
func TestExampleConfigFile(t *testing.T) {
	c := defaultConfig()
	if err := c.loadFile("deploy/audiocheck-client.conf", c.settings()); err != nil {
		t.Fatal(err)
	}
	if err := c.validate(); err != nil {
		t.Fatal(err)
	}
}

func TestConfigPrecedence(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "a.conf")
	os.WriteFile(path, []byte(`
[REFLECTOR]
CALLSIGN=OE9SAU-AC
AUTH_KEY="se#cret"   ; comment
[ECHO]
ENABLED=yes
DELAY=1.5
[HUM]
MAINS_HZ=60
`), 0o600)
	t.Setenv("AUDIOCHECK_ECHO_MAX", "30s")
	c, _, err := loadConfig([]string{"-config", path, "-mains-hz", "50", "-echo=false"})
	if err != nil {
		t.Fatal(err)
	}
	if c.AuthKey != "se#cret" {
		t.Errorf("quoted value: %q", c.AuthKey)
	}
	if c.EchoDelay != 1500*time.Millisecond || c.EchoMax != 30*time.Second {
		t.Errorf("durations: %v %v", c.EchoDelay, c.EchoMax)
	}
	if c.MainsHz != 50 || c.EchoEnabled {
		t.Errorf("flags must override file: mains=%v echo=%v", c.MainsHz, c.EchoEnabled)
	}
}
