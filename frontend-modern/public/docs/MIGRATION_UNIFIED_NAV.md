# Migration Guide: Unified Navigation

Early Pulse v6 release candidates (`v6.0.0-rc.1` to `rc.5`) grouped pages by task,
under `/infrastructure`, `/workloads`, `/storage` and `/recovery`. That layout was
withdrawn in `v6.0.0-rc.6`. Pulse v6 uses the platform navigation known from v5
(Map, Proxmox, Docker, Kubernetes, TrueNAS, vSphere, Machines,
Availability, Alerts, Patrol, Actions, and Settings).

**Actions** is a section of **Alerts**, and **Availability** appears once you have
a check.

You need this guide only if you have bookmarks, runbooks or automation that use
the withdrawn routes.

## Update old links

| Old route | Use instead |
|---|---|
| `/infrastructure?source=pmg` | `/proxmox/mail`, or the relevant Proxmox sub-page |
| `/workloads?type=k8s` | `/kubernetes` |
| `/storage` | The Storage view on the platform's own page |
| `/recovery` | The Recovery or Backups view on the platform's own page |

The `/api/resources` and `/api/recovery/*` APIs did not change.

## Keyboard shortcuts

- `g p` Proxmox, `g d` Docker, `g k` Kubernetes, `g n` TrueNAS,
  `g v` vSphere, `g s` Machines, `g c` Availability
- `g a` Alerts, `g r` Patrol, `g t` Settings, `?` shortcuts help

Platform shortcuts appear only for visible configured platforms, and `g r` is
available only when AI/Patrol is enabled and configured. Press `/` to focus
search or `Cmd+K` / `Ctrl+K` for the command palette.
