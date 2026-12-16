//go:build linux && !release

package hostagent

import (
	"context"
	"strings"
	"testing"

	agentshost "github.com/rcourtman/pulse-go-rewrite/pkg/agents/host"
)

const (
	debImage = "linux-image-6.12.121+deb13-amd64"
	pveImage = "proxmox-kernel-7.0.14-34-pve-signed"
)

func TestKernelInventoryReadOnly(t *testing.T) {
	var calls int
	query := func(_ context.Context, key string, files bool) (string, bool) {
		calls++
		switch key {
		case "linux-image-*":
			return debImage + "\tinstalled\tok\t6.12.121-1\tamd64\nlinux-image-amd64\tinstalled\tok\t1\tamd64\nlinux-image-6.1-old\tconfig-files\tok\t1\tamd64\n", !files
		case "pve-kernel-*":
			return "", !files
		case "proxmox-kernel-*":
			return "proxmox-kernel-helper\tinstalled\tok\t1\tall\nproxmox-kernel-7.0\tinstalled\tok\t7.0.14-34\tall\n" + pveImage + ":amd64\tinstalled\tok\t7.0.14-34\tamd64\n", !files
		case debImage:
			return "/.\n/boot/vmlinuz-6.12.121+deb13-amd64\n/usr/lib/modules/secret\n", files
		case pveImage + ":amd64":
			return "/boot/vmlinuz-7.0.14-34-pve\n", files
		case "proxmox-kernel-7.0":
			return "/usr/share/doc/example\n", files
		default:
			t.Fatalf("unexpected query %q", key)
			return "", false
		}
	}
	got := readKernelInventory(t.Context(), query)
	if got.Unverified || calls != 9 || len(got.Images) != 2 || got.Images[0].Package != debImage || got.Images[1].Package != pveImage || got.Images[1].Release != "7.0.14-34-pve" {
		t.Fatalf("%+v (%d calls)", got, calls)
	}
}

func TestKernelInventoryInconclusive(t *testing.T) {
	const row = debImage + "\tinstalled\tok\t6.12.121-1\tamd64\n"
	const path = "/boot/vmlinuz-6.12.121+deb13-amd64\n"
	for _, tc := range []struct {
		name, initial, manifest string
		fail, changed           bool
	}{
		{"no image evidence", "", "", false, false},
		{"partial failure", row, path, true, false},
		{"configuration pending", strings.Replace(row, "installed", "unpacked", 1), path, false, false},
		{"needs reinstall", strings.Replace(row, "ok", "reinstreq", 1), path, false, false},
		{"incomplete row", strings.TrimSpace(row), path, false, false},
		{"no manifest", row, "", false, false},
		{"broken image", row, "/usr/share/doc\n", false, false},
		{"non-path diagnostic", row, path + "error\n", false, false},
		{"multiple images", row, path + path, false, false},
		{"name mismatch", row, "/boot/vmlinuz-6.1-old\n", false, false},
		{"truncated list", row, strings.TrimSpace(path), false, false},
		{"changed version", row, path, false, true},
		{"limit", strings.Repeat(row, agentshost.MaxKernelImages+1), path, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			count := 0
			got := readKernelInventory(t.Context(), func(_ context.Context, key string, files bool) (string, bool) {
				if files {
					return tc.manifest, !tc.fail
				}
				if key != "linux-image-*" {
					return "", true
				}
				count++
				if tc.changed && count > 1 {
					return strings.Replace(row, "-1\t", "-2\t", 1), true
				}
				return tc.initial, true
			})
			if !got.Unverified || len(got.Images) > 0 {
				t.Fatalf("claimed evidence: %+v", got)
			}
		})
	}
}

func TestKernelInventoryQueryBoundary(t *testing.T) {
	for _, arg := range []string{"--root=/tmp", "apt-get", "*", "linux-image-1;id", "linux-image-* /tmp", "/bin/sh", "proxmox-kernel-helper", "pve-kernel-1\n"} {
		for _, files := range []bool{true, false} {
			if _, ok := runKernelQuery(t.Context(), arg, files); ok {
				t.Fatalf("unexpected operand %q", arg)
			}
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if got := inspectInstalledKernels(ctx); !got.Unverified {
		t.Fatal("cancelled check returned evidence")
	}
}
