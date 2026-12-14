package readyup

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// Ready Up has no cfg files. Every setting has its default in the code; what
// is changed (by `ru config set`, the installer or csm) is saved in one JSON
// file per server, mode 0600:
//
//	{"version": 1,
//	 "settings": {"readyup_license_key": "ATL1...", ...},
//	 "plugins": {"fleet": {"url": "...", "enroll_key": "..."}}}
//
// csm writes the license key (settings) and the fleet link (plugins.fleet)
// there and keeps every other key as it is.

// ConfigRel is Ready Up's settings file, relative to a server root.
const ConfigRel = "game/csgo/readyup/config.json"

// ConfigPath is Ready Up's settings file of the server at serverDir.
func ConfigPath(serverDir string) string {
	return filepath.Join(serverDir, filepath.FromSlash(ConfigRel))
}

// Config is Ready Up's config.json. Values Ready Up reads are strings (it also
// takes JSON booleans and numbers, which are kept as they are).
type Config struct {
	Version  int                       `json:"version"`
	Settings map[string]any            `json:"settings,omitempty"`
	Plugins  map[string]map[string]any `json:"plugins,omitempty"`
}

// ReadConfig reads a config.json; a missing file is an empty Config.
func ReadConfig(path string) (Config, error) {
	c := Config{Version: 1}
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return c, nil
	}
	if err != nil {
		return c, err
	}
	if err := json.Unmarshal(data, &c); err != nil {
		return c, fmt.Errorf("%s: %w", path, err)
	}
	if c.Version == 0 {
		c.Version = 1
	}
	return c, nil
}

// Setting is a top-level setting as a string ("" when unset).
func (c Config) Setting(key string) string { return valueString(c.Settings[key]) }

// Plugin is a plugin's setting as a string ("" when unset).
func (c Config) Plugin(plugin, key string) string { return valueString(c.Plugins[plugin][key]) }

// SetSetting sets a top-level setting; "" removes it.
func (c *Config) SetSetting(key, value string) {
	if value == "" {
		delete(c.Settings, key)
		return
	}
	if c.Settings == nil {
		c.Settings = map[string]any{}
	}
	c.Settings[key] = value
}

// SetPlugin sets a plugin's setting; "" removes it (and an empty section).
func (c *Config) SetPlugin(plugin, key, value string) {
	if value == "" {
		if sec := c.Plugins[plugin]; sec != nil {
			delete(sec, key)
			if len(sec) == 0 {
				delete(c.Plugins, plugin)
			}
		}
		return
	}
	if c.Plugins == nil {
		c.Plugins = map[string]map[string]any{}
	}
	if c.Plugins[plugin] == nil {
		c.Plugins[plugin] = map[string]any{}
	}
	c.Plugins[plugin][key] = value
}

func valueString(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case bool:
		if x {
			return "1"
		}
		return "0"
	default:
		b, _ := json.Marshal(x)
		return string(b)
	}
}

// UpdateConfig reads the config.json at path (when it is missing: seedFrom, if
// set, else empty), lets change edit it and writes it back atomically, mode
// 0600, when change reports a change. chown, when set, gets the readyup dir
// and the file (the CS2 user must own them; Ready Up writes the file too).
func UpdateConfig(path, seedFrom string, chown func(string) error, change func(*Config) bool) (bool, error) {
	from := path
	if _, err := os.Stat(path); os.IsNotExist(err) && seedFrom != "" {
		from = seedFrom
	}
	c, err := ReadConfig(from)
	if err != nil {
		return false, err
	}
	if !change(&c) && from == path {
		return false, nil
	}
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return false, err
	}
	data = append(data, '\n')
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return false, err
	}
	if chown != nil {
		_ = chown(dir)
	}
	tmp := path + ".csm-tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return false, err
	}
	if err := os.Chmod(tmp, 0o600); err != nil {
		_ = os.Remove(tmp)
		return false, err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return false, err
	}
	if chown != nil {
		if err := chown(path); err != nil {
			return true, err
		}
	}
	return true, nil
}
