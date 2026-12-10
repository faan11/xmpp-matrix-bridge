package connector

import (
	_ "embed"
	"fmt"
	"strings"
	"text/template"
	"time"

	up "go.mau.fi/util/configupgrade"
	"gopkg.in/yaml.v3"
)

//go:embed example-config.yaml
var ExampleConfig string

type PresenceConfig struct {
	Show     string `yaml:"show"`
	Status   string `yaml:"status"`
	Priority int    `yaml:"priority"`
}

type OMEMOConfig struct {
	Enabled bool `yaml:"enabled"`
}

type Config struct {
	DisplaynameTemplate  string         `yaml:"displayname_template"`
	Resource             string         `yaml:"resource"`
	Presence             PresenceConfig `yaml:"presence"`
	PingInterval         time.Duration  `yaml:"ping_interval"`
	InsecureSkipVerify   bool           `yaml:"insecure_skip_verify"`
	MediaAllowPrivateIPs bool           `yaml:"media_allow_private_ips"`
	OMEMO                OMEMOConfig    `yaml:"omemo"`

	displaynameTemplate *template.Template `yaml:"-"`
}

type umConfig Config

func (c *Config) UnmarshalYAML(node *yaml.Node) error {
	err := node.Decode((*umConfig)(c))
	if err != nil {
		return err
	}
	return c.PostProcess()
}

func (c *Config) PostProcess() error {
	var err error
	c.displaynameTemplate, err = template.New("displayname").Parse(c.DisplaynameTemplate)
	if err != nil {
		return err
	}
	if _, err = c.FormatDisplayname(DisplaynameParams{JID: "user@example.org"}); err != nil {
		return fmt.Errorf("failed to execute displayname template: %w", err)
	}
	switch c.Presence.Show {
	case "", "away", "chat", "dnd", "xa":
	default:
		return fmt.Errorf("invalid presence.show %q", c.Presence.Show)
	}
	if c.PingInterval <= 0 {
		c.PingInterval = time.Minute
	}
	if c.Resource == "" {
		c.Resource = "matrix-bridge"
	}
	return nil
}

type DisplaynameParams struct {
	Name string
	Nick string
	JID  string
}

func (c *Config) FormatDisplayname(params DisplaynameParams) (string, error) {
	var buf strings.Builder
	err := c.displaynameTemplate.Execute(&buf, params)
	return buf.String(), err
}

func upgradeConfig(helper up.Helper) {
	helper.Copy(up.Str, "displayname_template")
	helper.Copy(up.Str, "resource")
	helper.Copy(up.Str, "presence", "show")
	helper.Copy(up.Str, "presence", "status")
	helper.Copy(up.Int, "presence", "priority")
	helper.Copy(up.Str|up.Int, "ping_interval")
	helper.Copy(up.Bool, "insecure_skip_verify")
	helper.Copy(up.Bool, "media_allow_private_ips")
	helper.Copy(up.Bool, "omemo", "enabled")
}

func (xc *XMPPConnector) GetConfig() (string, any, up.Upgrader) {
	return ExampleConfig, &xc.Config, &up.StructUpgrader{
		SimpleUpgrader: up.SimpleUpgrader(upgradeConfig),
		Blocks: [][]string{
			{"resource"},
			{"presence"},
			{"ping_interval"},
			{"insecure_skip_verify"},
			{"media_allow_private_ips"},
			{"omemo"},
		},
		Base: ExampleConfig,
	}
}
