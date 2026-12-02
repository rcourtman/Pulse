package api

import (
	"errors"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
)

type stubTrueNASConfigReader struct {
	instances []config.TrueNASInstance
	err       error
}

func (s stubTrueNASConfigReader) LoadTrueNASConfigReadOnly() ([]config.TrueNASInstance, error) {
	return s.instances, s.err
}

func TestConfiguredIntegrationsFromSources(t *testing.T) {
	t.Run("Proxmox implies Storage", func(t *testing.T) {
		got := configuredIntegrationsFromSources(&config.Config{
			PVEInstances: []config.PVEInstance{{Name: "pve1"}},
		}, nil)
		if !got.Proxmox || !got.Storage || got.PBS || got.PMG || got.Docker || got.Kubernetes {
			t.Fatalf("unexpected Proxmox configured integrations: %+v", got)
		}
	})

	t.Run("PMG and PBS and guest Docker detection are preserved", func(t *testing.T) {
		got := configuredIntegrationsFromSources(&config.Config{
			PBSInstances:                      []config.PBSInstance{{Name: "pbs1"}},
			PMGInstances:                      []config.PMGInstance{{Name: "pmg1"}},
			EnableProxmoxGuestDockerDetection: true,
		}, nil)
		if !got.PBS || !got.Storage || !got.PMG || !got.Docker || got.Proxmox {
			t.Fatalf("unexpected mixed configured integrations: %+v", got)
		}
	})

	t.Run("TrueNAS config enables Storage and fails open on read error", func(t *testing.T) {
		got := configuredIntegrationsFromSources(&config.Config{}, stubTrueNASConfigReader{
			instances: []config.TrueNASInstance{{Name: "nas1"}},
		})
		if !got.Storage {
			t.Fatalf("expected TrueNAS instance to enable Storage, got %+v", got)
		}

		errGot := configuredIntegrationsFromSources(&config.Config{}, stubTrueNASConfigReader{
			err: errors.New("decrypt failed"),
		})
		if !errGot.Storage {
			t.Fatalf("expected TrueNAS read error to fail open on Storage, got %+v", errGot)
		}
	})
}
