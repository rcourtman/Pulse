package config

import (
	"errors"
	"io/fs"
	"os"

	"github.com/rcourtman/pulse-go-rewrite/internal/relay"
	"github.com/rs/zerolog/log"
)

// SaveRelayConfig stores relay settings, encrypting when a crypto manager is available.
func (c *ConfigPersistence) SaveRelayConfig(cfg relay.Config) error {
	if err := saveJSON(c, c.relayFile, cfg, true); err != nil {
		return err
	}

	log.Info().Str("file", c.relayFile).Bool("enabled", cfg.Enabled).Msg("Relay configuration saved")
	return nil
}

// LoadRelayConfig retrieves the persisted relay settings. Returns default config if none exists.
// PULSE_RELAY_ENABLED / PULSE_RELAY_SERVER env vars override the file values
// after load — see relay.ApplyEnvOverrides for the precedence rules.
func (c *ConfigPersistence) LoadRelayConfig() (*relay.Config, error) {
	return c.loadRelayConfig(false)
}

// LoadRelayConfigReadOnly retrieves persisted relay settings without rewriting legacy plaintext files.
func (c *ConfigPersistence) LoadRelayConfigReadOnly() (*relay.Config, error) {
	return c.loadRelayConfig(true)
}

func (c *ConfigPersistence) loadRelayConfig(readOnly bool) (*relay.Config, error) {
	cfg := relay.DefaultConfig()
	var err error
	if readOnly {
		err = loadJSONReadOnly(c, c.relayFile, true, cfg)
	} else {
		err = loadJSON(c, c.relayFile, true, cfg)
	}
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) && !os.IsNotExist(err) {
			return nil, err
		}
		// File absent: cfg is already the default; fall through to env overrides.
	}
	relay.ApplyEnvOverrides(cfg)
	return cfg, nil
}
