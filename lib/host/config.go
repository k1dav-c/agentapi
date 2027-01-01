package host

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"gopkg.in/yaml.v3"

	"github.com/coder/agentapi/lib/userconfig"
)

// ConfigKey is the section of ~/.agentapi/config.yaml agentapi host reads.
// agentapi server leaves it alone.
const ConfigKey = "host"

// Config is the host section of the config file, and the hub it names.
// Keys the section had for issue jobs, before 7.0, are ignored.
type Config struct {
	// UsageReport is whether the machine's usage is reported to the hub; on
	// unless false. --no-usage-report and AGENTAPI_HOST_NO_USAGE_REPORT
	// turn it off too.
	UsageReport *bool `yaml:"usage-report"`

	// Path is the config file.
	Path string `yaml:"-"`
	// HubURL is the hub's webhook URL, the config file's webhook-url.
	HubURL string `yaml:"-"`
	// HubSecret signs the reports: the config file's webhook-secret, the
	// machine's key.
	HubSecret string `yaml:"-"`
}

// LoadConfig reads the config file at path, by default
// ~/.agentapi/config.yaml.
func LoadConfig(path string) (Config, error) {
	if path == "" {
		var err error
		if path, err = userconfig.DefaultPath(); err != nil {
			return Config{}, err
		}
	}
	file, err := userconfig.Load(path)
	if err != nil {
		return Config{}, err
	}
	var config Config
	if section, ok := file[ConfigKey]; ok {
		data, err := yaml.Marshal(section)
		if err != nil {
			return Config{}, err
		}
		if err := yaml.Unmarshal(data, &config); err != nil {
			return Config{}, fmt.Errorf("read %s of %s: %w", ConfigKey, path, err)
		}
	}
	config.Path = path
	config.HubURL, _ = file["webhook-url"].(string)
	config.HubSecret, _ = file["webhook-secret"].(string)
	return config, nil
}

// HasHub is whether the config file names a hub to report to.
func (c Config) HasHub() bool { return c.HubURL != "" && c.HubSecret != "" }

// ReportsUsage is whether the machine's usage is reported, once there is a
// hub.
func (c Config) ReportsUsage() bool { return c.UsageReport == nil || *c.UsageReport }

// Executable is the path of this program, as PATH names it when it does
// (a symlink such as /usr/local/bin/agentapi), so a later update of the
// file it points to applies.
func Executable() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("find this program: %w", err)
	}
	if onPath, err := exec.LookPath("agentapi"); err == nil {
		if a, errA := os.Stat(onPath); errA == nil {
			if b, errB := os.Stat(exe); errB == nil && os.SameFile(a, b) {
				if abs, err := filepath.Abs(onPath); err == nil {
					return abs, nil
				}
			}
		}
	}
	return exe, nil
}
