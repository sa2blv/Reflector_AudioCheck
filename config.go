package main

// Configuration handling.
//
// Settings are applied in this order (later wins):
//   1. built-in defaults
//   2. config file (INI format, same style as svxreflector.conf)
//   3. environment variables (AUDIOCHECK_*)
//   4. command line flags

import (
	"bufio"
	"flag"
	"fmt"
	"log"
	"os"
	"strconv"
	"strings"
	"time"
)

const defaultConfigPath = "/etc/audiocheck-client/audiocheck-client.conf"

type Config struct {
	Host     string
	Port     int
	Callsign string
	AuthKey  string
	TG       int

	HTTPAddr string
	WebDir   string
	ReadOnly bool

	StreamEnabled bool
	MaxListeners  int

	AgcEnabled bool
	TargetDbfs float64

	EchoEnabled bool
	EchoDelay   time.Duration
	EchoMax     time.Duration

	MainsHz      float64
	HumHarmonics int

	NodeLocation string
	Sysop        string
}

func defaultConfig() Config {
	return Config{
		Host:          "127.0.0.1",
		Port:          5300,
		TG:            9998,
		HTTPAddr:      "127.0.0.1:8098",
		StreamEnabled: true,
		MaxListeners:  10,
		TargetDbfs:    -12,
		EchoDelay:     time.Second,
		EchoMax:       60 * time.Second,
		MainsHz:       50,
		HumHarmonics:  20,
		NodeLocation:  "AudioCheck",
		Sysop:         "AudioCheck",
	}
}

// setting describes one configuration value and where it can come from.
type setting struct {
	section, key string // config file
	env          string // environment variable
	flag         string // command line flag
	usage        string
	isBool       bool
	set          func(string) error
	value        func() string // current value, shown as flag default
}

func strSetting(p *string) (func(string) error, func() string) {
	return func(v string) error { *p = v; return nil },
		func() string { return *p }
}

func intSetting(p *int) (func(string) error, func() string) {
	return func(v string) error {
			n, err := strconv.Atoi(v)
			if err != nil {
				return fmt.Errorf("not an integer: %q", v)
			}
			*p = n
			return nil
		},
		func() string { return strconv.Itoa(*p) }
}

func floatSetting(p *float64) (func(string) error, func() string) {
	return func(v string) error {
			n, err := strconv.ParseFloat(v, 64)
			if err != nil {
				return fmt.Errorf("not a number: %q", v)
			}
			*p = n
			return nil
		},
		func() string { return strconv.FormatFloat(*p, 'f', -1, 64) }
}

func boolSetting(p *bool) (func(string) error, func() string) {
	return func(v string) error {
			b, err := parseBool(v)
			if err != nil {
				return err
			}
			*p = b
			return nil
		},
		func() string { return strconv.FormatBool(*p) }
}

func durSetting(p *time.Duration) (func(string) error, func() string) {
	return func(v string) error {
			d, err := parseDuration(v)
			if err != nil {
				return err
			}
			*p = d
			return nil
		},
		func() string { return p.String() }
}

// parseBool accepts 1/0, true/false, yes/no, on/off.
func parseBool(v string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true, nil
	case "0", "false", "no", "off":
		return false, nil
	}
	return false, fmt.Errorf("not a boolean: %q", v)
}

// parseDuration accepts Go durations ("1.5s", "500ms") or plain seconds ("2").
func parseDuration(v string) (time.Duration, error) {
	v = strings.TrimSpace(v)
	if f, err := strconv.ParseFloat(v, 64); err == nil {
		return time.Duration(f * float64(time.Second)), nil
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		return 0, fmt.Errorf("not a duration: %q", v)
	}
	return d, nil
}

func (c *Config) settings() []setting {
	var s []setting
	add := func(section, key, env, fl, usage string,
		set func(string) error, value func() string) {
		s = append(s, setting{section: section, key: key, env: env, flag: fl,
			usage: usage, set: set, value: value})
	}
	var set func(string) error
	var val func() string

	set, val = strSetting(&c.Host)
	add("REFLECTOR", "HOST", "AUDIOCHECK_HOST", "host", "reflector host name or IP address", set, val)
	set, val = intSetting(&c.Port)
	add("REFLECTOR", "PORT", "AUDIOCHECK_PORT", "port", "reflector port (TCP and UDP)", set, val)
	set, val = strSetting(&c.Callsign)
	add("REFLECTOR", "CALLSIGN", "AUDIOCHECK_CALLSIGN", "callsign", "user from [USERS], must match ACCEPT_CALLSIGN (e.g. OE9SAU-AC)", set, val)
	set, val = strSetting(&c.AuthKey)
	add("REFLECTOR", "AUTH_KEY", "AUDIOCHECK_AUTH_KEY", "auth-key", "password from [PASSWORDS] (prefer config file or env)", set, val)
	set, val = intSetting(&c.TG)
	add("REFLECTOR", "TG", "AUDIOCHECK_TG", "tg", "AudioCheck talk group", set, val)
	set, val = strSetting(&c.NodeLocation)
	add("REFLECTOR", "NODE_LOCATION", "AUDIOCHECK_NODE_LOCATION", "node-location", "location shown in the reflector status page", set, val)
	set, val = strSetting(&c.Sysop)
	add("REFLECTOR", "SYSOP", "AUDIOCHECK_SYSOP", "sysop", "sysop shown in the reflector status page", set, val)

	set, val = strSetting(&c.HTTPAddr)
	add("HTTP", "LISTEN", "AUDIOCHECK_HTTP", "http", "HTTP listen address", set, val)
	set, val = strSetting(&c.WebDir)
	add("HTTP", "WEB_DIR", "AUDIOCHECK_WEB_DIR", "web-dir", "serve web pages from this directory instead of the built-in ones", set, val)
	set, val = boolSetting(&c.ReadOnly)
	add("HTTP", "READONLY", "AUDIOCHECK_READONLY", "readonly", "disable AGC control via HTTP", set, val)
	s[len(s)-1].isBool = true
	set, val = boolSetting(&c.StreamEnabled)
	add("HTTP", "STREAM", "AUDIOCHECK_STREAM", "stream", "allow listening to the TG audio in the web page", set, val)
	s[len(s)-1].isBool = true
	set, val = intSetting(&c.MaxListeners)
	add("HTTP", "MAX_LISTENERS", "AUDIOCHECK_MAX_LISTENERS", "max-listeners", "maximum number of simultaneous web listeners", set, val)

	set, val = boolSetting(&c.AgcEnabled)
	add("AGC", "ENABLED", "AUDIOCHECK_AGC", "agc", "enable AGC at startup", set, val)
	s[len(s)-1].isBool = true
	set, val = floatSetting(&c.TargetDbfs)
	add("AGC", "TARGET_DBFS", "AUDIOCHECK_TARGET_DBFS", "target", "AGC target level in dBFS (-36 .. -6)", set, val)

	set, val = boolSetting(&c.EchoEnabled)
	add("ECHO", "ENABLED", "AUDIOCHECK_ECHO", "echo", "echo mode: play back the transmission after PTT release", set, val)
	s[len(s)-1].isBool = true
	set, val = durSetting(&c.EchoDelay)
	add("ECHO", "DELAY", "AUDIOCHECK_ECHO_DELAY", "echo-delay", "pause before echo playback", set, val)
	set, val = durSetting(&c.EchoMax)
	add("ECHO", "MAX_LENGTH", "AUDIOCHECK_ECHO_MAX", "echo-max", "maximum recording length for echo", set, val)

	set, val = floatSetting(&c.MainsHz)
	add("HUM", "MAINS_HZ", "AUDIOCHECK_MAINS_HZ", "mains-hz", "mains frequency for hum detection: 50, 60 or 0 (off)", set, val)
	set, val = intSetting(&c.HumHarmonics)
	add("HUM", "HARMONICS", "AUDIOCHECK_HUM_HARMONICS", "hum-harmonics", "number of harmonics to check (up to 1000 Hz)", set, val)

	return s
}

// loadFile reads an INI style config file:
//
//	[SECTION]
//	KEY=value      # comments start with # or ;
//	KEY="quoted value"
func (c *Config) loadFile(path string, settings []setting) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()

	byKey := map[string]setting{}
	for _, s := range settings {
		byKey[s.section+"/"+s.key] = s
	}

	section := ""
	sc := bufio.NewScanner(f)
	lineNo := 0
	for sc.Scan() {
		lineNo++
		line := strings.TrimSpace(sc.Text())
		if line == "" || line[0] == '#' || line[0] == ';' {
			continue
		}
		if line[0] == '[' {
			if !strings.HasSuffix(line, "]") {
				return fmt.Errorf("%s:%d: invalid section header", path, lineNo)
			}
			section = strings.ToUpper(strings.TrimSpace(line[1 : len(line)-1]))
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			return fmt.Errorf("%s:%d: expected KEY=value", path, lineNo)
		}
		key = strings.ToUpper(strings.TrimSpace(key))
		value = strings.TrimSpace(value)
		if strings.HasPrefix(value, `"`) {
			// Quoted value: may contain # and ; (e.g. passwords).
			end := strings.Index(value[1:], `"`)
			if end < 0 {
				return fmt.Errorf("%s:%d: missing closing quote", path, lineNo)
			}
			rest := strings.TrimSpace(value[end+2:])
			if rest != "" && rest[0] != '#' && rest[0] != ';' {
				return fmt.Errorf("%s:%d: text after closing quote", path, lineNo)
			}
			value = value[1 : end+1]
		} else if i := strings.IndexAny(value, "#;"); i >= 0 {
			// Inline comment (unquoted values only)
			value = strings.TrimSpace(value[:i])
		}
		s, ok := byKey[section+"/"+key]
		if !ok {
			return fmt.Errorf("%s:%d: unknown setting [%s] %s", path, lineNo, section, key)
		}
		if err := s.set(value); err != nil {
			return fmt.Errorf("%s:%d: %s: %v", path, lineNo, key, err)
		}
	}
	return sc.Err()
}

// loadConfig builds the final configuration from all sources.
func loadConfig(args []string) (Config, bool, error) {
	cfg := defaultConfig()
	settings := cfg.settings()

	// First pass: only find -config / -version, ignore everything else.
	configPath := os.Getenv("AUDIOCHECK_CONFIG")
	pre := flag.NewFlagSet("pre", flag.ContinueOnError)
	pre.SetOutput(nopWriter{})
	pre.StringVar(&configPath, "config", configPath, "")
	for _, s := range settings {
		if s.isBool {
			pre.Bool(s.flag, false, "")
		} else {
			pre.String(s.flag, "", "")
		}
	}
	showVersion := pre.Bool("version", false, "")
	_ = pre.Parse(args)

	// Config file
	if configPath != "" {
		if err := cfg.loadFile(configPath, settings); err != nil {
			return cfg, false, err
		}
	} else if _, err := os.Stat(defaultConfigPath); err == nil {
		configPath = defaultConfigPath
		if err := cfg.loadFile(configPath, settings); err != nil {
			return cfg, false, err
		}
	}

	// Environment
	for _, s := range settings {
		if v, ok := os.LookupEnv(s.env); ok {
			if err := s.set(v); err != nil {
				return cfg, false, fmt.Errorf("%s: %v", s.env, err)
			}
		}
	}

	// Command line flags (defaults show the value from file/env)
	fs := flag.NewFlagSet("audiocheck-client", flag.ExitOnError)
	fs.String("config", configPath, "config file (default "+defaultConfigPath+" if it exists)")
	fs.Bool("version", false, "print version and exit")
	for _, s := range settings {
		s := s
		usage := fmt.Sprintf("%s\n(config [%s] %s, env %s, current: %q)",
			s.usage, s.section, s.key, s.env, s.value())
		if s.flag == "auth-key" {
			usage = fmt.Sprintf("%s\n(config [%s] %s, env %s)",
				s.usage, s.section, s.key, s.env)
		}
		if s.isBool {
			// -echo  or  -echo=false
			fs.BoolFunc(s.flag, usage, s.set)
		} else {
			fs.Func(s.flag, usage, s.set)
		}
	}
	fs.Usage = func() {
		fmt.Fprintf(fs.Output(), "Usage: audiocheck-client [options]\n\n")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return cfg, false, err
	}
	if configPath != "" {
		log.Printf("using config file %s", configPath)
	}
	return cfg, *showVersion, nil
}

func (c Config) validate() error {
	if c.Callsign == "" {
		return fmt.Errorf("no callsign configured ([REFLECTOR] CALLSIGN)")
	}
	if c.AuthKey == "" {
		return fmt.Errorf("no password configured ([REFLECTOR] AUTH_KEY)")
	}
	if c.Port <= 0 || c.Port > 65535 {
		return fmt.Errorf("invalid port %d", c.Port)
	}
	if c.TG <= 0 {
		return fmt.Errorf("invalid talk group %d", c.TG)
	}
	if c.StreamEnabled && c.MaxListeners <= 0 {
		return fmt.Errorf("[HTTP] MAX_LISTENERS must be positive")
	}
	if c.MainsHz != 0 && c.MainsHz != 50 && c.MainsHz != 60 {
		return fmt.Errorf("[HUM] MAINS_HZ must be 50, 60 or 0")
	}
	if c.HumHarmonics < 1 || c.HumHarmonics > 20 {
		return fmt.Errorf("[HUM] HARMONICS must be between 1 and 20")
	}
	if c.EchoMax <= 0 {
		return fmt.Errorf("[ECHO] MAX_LENGTH must be positive")
	}
	return nil
}

type nopWriter struct{}

func (nopWriter) Write(p []byte) (int, error) { return len(p), nil }
