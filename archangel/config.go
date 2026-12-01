package main

// Config loader for the host daemon (archangel). main.go loads it once per process.
//
// Files: <dir>/common.yaml, then <dir>/<hostname>.yaml on top. Host wins.
// Maps merge key by key, recursively. Lists and scalars are replaced whole.
// A host section that is empty (`mon:`) keeps what common said for it.
//
// A section is ON when its top-level key is present in the merged result,
// even with an empty body. There is no sections list.
//
// How strictness works with two files: each file is decoded on its own with
// KnownFields(true), so a typo or wrong type is reported against the file it
// is in (with yaml.v3's line number). Only then are the two yaml.Node trees
// merged and the result decoded into the struct. The merged decode cannot hit
// a new error, because every key and type was already checked per file.
//
// Text values (mode, position, scale, transform, usb ids) are Go strings, not
// numbers. yaml.v3 hands a plain scalar to a string field as written, so an
// unquoted 0x0 stays "0x0" (not 0), 1.50 stays "1.50" and 1bf2 stays "1bf2".
// monconf.go prints scale as text, so a float would lose that. The shipped
// files quote them anyway.

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"

	"gopkg.in/yaml.v3"
)

// Config is the merged result. Read a section's on/off with Has.
type Config struct {
	Mon   CfgMon   `yaml:"mon"`
	Input CfgInput `yaml:"input"`
	on    map[string]bool
}

// Has reports whether a top-level section ("mon", "input") is switched on.
func (c *Config) Has(section string) bool { return c.on[section] }

// InputOn is whether the daemon does any keyboard work (the Duo's detachable
// keyboard): the input section is present and duo_kbd is enabled.
func (c *Config) InputOn() bool { return c.Has("input") && c.Input.DuoKbd.Enabled }

// theCfg is the process-wide config, set once by main (setCfg). Code that has
// an env struct (monEnv) carries it there; the rest calls cfg().
var theCfg atomic.Pointer[Config]

func setCfg(c *Config) { theCfg.Store(c) }

// cfg is the loaded config, or the built-in defaults when none was loaded
// (tests, or a daemon whose config was broken).
func cfg() *Config {
	if c := theCfg.Load(); c != nil {
		return c
	}
	d := cfgDefaults()
	return &d
}

type CfgMon struct {
	// Used when a monitor has no saved layout, keyed by connector.
	// Anything not listed falls back to preferred / auto / 1 (monFallback).
	Defaults map[string]CfgOutput `yaml:"defaults"`
	// Internal panels of the Duo: [top, bottom].
	Panels []string `yaml:"panels"`
	// Switch a panel off while a USB device is present.
	Rules []CfgRule `yaml:"rules"`
	// Rotation table, keyed by name (normal, bottom-up, left-up, right-up).
	Rotation   map[string]CfgRotation `yaml:"rotation"`
	Autorotate bool                   `yaml:"autorotate"`
	Brightness CfgBrightness          `yaml:"brightness"`
	// KVM: which input each monitor shows for each machine (identity -> host
	// -> input), and what the shell calls each host.
	Inputs      CfgInputs         `yaml:"inputs"`
	InputLabels map[string]string `yaml:"input_labels"`
}

type CfgOutput struct {
	Mode     string `yaml:"mode"`
	Position string `yaml:"position"`
	Scale    string `yaml:"scale"`
}

type CfgRule struct {
	Off      string `yaml:"off"`       // connector to switch off
	WhileUSB string `yaml:"while_usb"` // "vendor:product" that triggers it
}

type CfgRotation struct {
	Transform string `yaml:"transform"`
	Top       string `yaml:"top"`    // position of the top panel, "" = none
	Bottom    string `yaml:"bottom"` // position of the bottom panel, "" = none
}

type CfgBrightness struct {
	Step     int `yaml:"step"`      // percent per key press
	FineStep int `yaml:"fine_step"` // percent per press near the bottom
	FineAt   int `yaml:"fine_at"`   // "near the bottom": at or below this
}

// Next is bstep (brightness.go) driven by the config.
func (b CfgBrightness) Next(pct int, up bool) int {
	if up {
		if pct < b.FineAt {
			return pct + b.FineStep
		}
		return pct + b.Step
	}
	if pct <= b.FineAt {
		return pct - b.FineStep
	}
	return pct - b.Step
}

type CfgInput struct {
	DuoKbd CfgDuoKbd `yaml:"duo_kbd"`
}

type CfgDuoKbd struct {
	Enabled   bool   `yaml:"enabled"`
	Vendor    string `yaml:"vendor"`
	Product   string `yaml:"product"`    // docked, over the pogo pins
	ProductBT string `yaml:"product_bt"` // lifted off, on bluetooth
}

// cfgDefaults is the built-in config: only mon on, brightness as it is today.
func cfgDefaults() Config {
	return Config{
		Mon: CfgMon{Brightness: CfgBrightness{Step: 5, FineStep: 1, FineAt: 5}},
		on:  map[string]bool{"mon": true},
	}
}

// cfgDir is $XDG_CONFIG_HOME/archangel, else ~/.config/archangel.
func cfgDir() string {
	if x := os.Getenv("XDG_CONFIG_HOME"); x != "" {
		return filepath.Join(x, "archangel")
	}
	return filepath.Join(os.Getenv("HOME"), ".config", "archangel")
}

// cfgHostname: $HOSTNAME, else /etc/hostname, else "unknown".
func cfgHostname() string {
	if h := os.Getenv("HOSTNAME"); h != "" {
		return h
	}
	if b, err := os.ReadFile("/etc/hostname"); err == nil {
		if h := strings.TrimSpace(string(b)); h != "" {
			return h
		}
	}
	return "unknown"
}

// loadConfig reads common.yaml then <host>.yaml from dir. Missing files are
// fine. A file that does not parse, has an unknown key or a wrong type is an
// error naming that file (and the line, from yaml.v3).
func loadConfig(dir, host string) (*Config, error) {
	var merged *yaml.Node
	for _, name := range []string{"common.yaml", host + ".yaml"} {
		path := filepath.Join(dir, name)
		data, err := os.ReadFile(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		dec := yaml.NewDecoder(bytes.NewReader(data))
		dec.KnownFields(true)
		if err := dec.Decode(&Config{}); err != nil && !errors.Is(err, io.EOF) {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		var doc yaml.Node
		if err := yaml.Unmarshal(data, &doc); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		if doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 {
			continue // empty file
		}
		top := doc.Content[0]
		if top.Kind != yaml.MappingNode {
			if top.Tag == "!!null" {
				continue // only comments
			}
			return nil, fmt.Errorf("%s: top level must be a mapping", path)
		}
		merged = mergeNode(merged, top)
	}
	cfg := cfgDefaults()
	if merged == nil {
		return &cfg, nil
	}
	if err := merged.Decode(&cfg); err != nil {
		return nil, fmt.Errorf("config in %s: %w", dir, err)
	}
	cfg.on = map[string]bool{}
	for i := 0; i < len(merged.Content); i += 2 {
		cfg.on[merged.Content[i].Value] = true
	}
	return &cfg, nil
}

// mergeNode lays over on top of base: mappings merge by key, anything else is
// replaced. A null over a mapping (an empty `section:`) keeps the mapping.
func mergeNode(base, over *yaml.Node) *yaml.Node {
	if base == nil {
		return over
	}
	if base.Kind != yaml.MappingNode {
		return over
	}
	if over.Kind == yaml.ScalarNode && over.Tag == "!!null" {
		return base
	}
	if over.Kind != yaml.MappingNode {
		return over
	}
	for i := 0; i < len(over.Content); i += 2 {
		k, v := over.Content[i], over.Content[i+1]
		found := false
		for j := 0; j < len(base.Content); j += 2 {
			if base.Content[j].Value == k.Value {
				base.Content[j+1] = mergeNode(base.Content[j+1], v)
				found = true
				break
			}
		}
		if !found {
			base.Content = append(base.Content, k, v)
		}
	}
	return base
}

// cfgMtimes is a fingerprint of the two config files (size and mtime each).
func cfgMtimes() string {
	var b strings.Builder
	for _, name := range []string{"common.yaml", cfgHostname() + ".yaml"} {
		if st, err := os.Stat(filepath.Join(cfgDir(), name)); err == nil {
			fmt.Fprintf(&b, "%s %d %d;", name, st.Size(), st.ModTime().UnixNano())
		}
	}
	return b.String()
}

// cfgFollow reloads the daemon's config when a file changed. `mon conf` reads
// the files on every run, so without this an edited rule reached Hyprland but
// not the daemon, whose kernel check then "repaired" screens that were right.
// A file that does not parse keeps the config that was running. Sections
// switching on or off (input, mon.inputs) still need a daemon restart: their
// watchers are started once.
func cfgFollow(stamp string) string {
	now := cfgMtimes()
	if now == stamp {
		return stamp
	}
	c, err := loadConfig(cfgDir(), cfgHostname())
	if err != nil {
		logf("config: changed but not loaded: %v", err)
		notifyCritical("archangel: config error", err.Error()+"\nStill running on the config from before the edit.")
		return now
	}
	setCfg(c)
	logf("config: reloaded")
	kTouch()
	return now
}
