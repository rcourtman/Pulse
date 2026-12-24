# See everything on one map

The map draws everything Pulse monitors on one screen: how traffic gets in,
what runs, and the storage, backups and hardware underneath. It draws itself
from what Pulse already collects. There is nothing to place by hand.

Open it from the **Map** tab on the left of the navigation bar (or the **Map** button at the top left of the header on narrower screens).

## Read the map

| Part | What it shows |
| --- | --- |
| **Ways in** | Reverse proxies, VPNs, DNS, and your router, switches and access points |
| Network pills | Each network, with how many things are on it, link speed and live throughput when active |
| **By host** frames (default) | Each host with its platform or OS badge (`Unraid`, `TrueNAS`, `Podman`, `macOS`, `Linux`, `Windows`, and so on) or version (`PVE`, `PBS`, `TrueNAS`, `K8s`, `Docker`), CPU, RAM, live CPU/memory meters (or link speed when meters are absent), automatically grouped inside cluster containers and containing its guests, runtime sections (`VMS`, `LXCS` / `CONTAINERS`, `DOCKER`, `APPS`, `PODS`), Compose stacks, inline storage pool usage bars and physical `DISKS` summary strip |
| **By role** boxes | Guests and containers grouped by purpose (**Media**, **Monitoring**, **Security**, and so on), with **Storage**, **Backups** and **Hardware** underneath |
| **Checks** | Availability checks on websites, services, machines without an agent and other devices |

Switch between **By host** and **By role** in the toolbar at any time. Your layout (**By host** or **By role**), density (**Detailed** or **Compact**) and **Live traffic** preference are saved automatically in your browser (while **Hide names** and temporary filters always reset on reload). In **By host** view, horizontal cards show each guest's VLAN accent stripe, VM or CT ID, last IPv4 octet, published ports and live rate or route. Host headers show platform and OS identity, host temperature (highlighted at 75 °C and above), GPU pills, **BUSY** NIC saturation, **DOWN** link counts, concise attention summary pills (`DISK`, `CPU`, `MEMORY`, `SMART`, `REBUILD`, alerts) and a platform-aware workload count (`guests`, `containers`, `pods`, `apps`, `VMs` or `workloads`). In **Detailed** mode, hosts with physical disk sensors also show a `DISKS` summary strip at the foot of the card. Clicking any host header opens that host's inspector drawer with its active warning reasons, local storage pools and workloads, plus a direct link to the host page. Inline storage pool bars surface **REBUILD**, **DEGRADED**, **FAULTED** and `<count> ERR` badges directly on affected pools. Connectors scale with reported NIC speed (`10G`, `2.5G`, `1G`, `100M`), take a single-network host's network colour or turn amber when saturated, and hover arcs draw static curved links (up to six links can show labels where space allows). **Save image** exports whichever layout and active filter you are viewing, including the link-speed key when speeds are collected.

In **By host** view every host hangs off one line from its network. Where a
short host would leave a gap beside a tall one, the short hosts are stacked in a
column so the map stays on one screen. **Shared storage**, **Backups** and
**Checks** sit underneath with no line to them, because they cover the whole
estate and not one host. A handful of checks are written out by name even in
**Compact**.

A Docker host that Pulse found by looking inside a Proxmox container is that
container, so the map draws it once: the guest and what runs inside it share
one box on the host the guest runs on, and **By role** lists no separate
machine for it. Pulse matches the two on the container's own ID, never on a
name, so a Docker host on another machine that happens to share a guest's
name stays a host of its own.

Where such a guest exists to run one app, and that app is the one container
of its kind inside it, the map draws one tile for the two: the guest's. Its
hover line says which container it runs in Docker as, and it carries the
container's published ports, routed names and updates. If the container is
stopped or unwell while the guest is not, it keeps a tile of its own so you
see the difference, and a search or filter shows both as they are.

Each tile has a status dot: healthy, needs attention, critical, not reporting
or off. A tile whose monitoring source has stopped reporting never shows a
green healthy dot. It switches to **not reporting** while keeping stronger
**critical** and **needs attention** verdicts ahead of staleness. If the entire
map goes two minutes without a new sample, healthy dots change to **not
reporting** in both layouts, the inspector and saved images. Off resources
stay off. New readings restore the reported health automatically. When a
monitoring source reports an explicit collection or polling failure, the tile
switches to **needs attention** (keeping stronger **critical** verdicts ahead
of it), displays a **POLL ERR** badge on host headers and a **Collection error**
badge with the failure detail in the inspector, and stays included in the
**Critical & warning** filter. When visible resources in your current view have
collection errors, have stopped reporting, or no fresh telemetry has arrived
recently across the estate, a warning banner above the map
(`Some map collections failed.`, `Some map readings are stale.`, or
`Map readings are stale.`) tells you that shown status and metrics reflect the
last received report rather than current conditions. The banner updates across
**By host** and **By role** layouts and active search or filters, hides when you
filter down to current-only resources or zero matches, avoids naming resources
and redacts raw error details when **Hide names** is enabled, and
clears automatically once fresh telemetry arrives. Map freshness checks, the
`Last sample <age>` pill, and inspector backup ages measure elapsed time
against live Pulse server wall time (synced from same-origin non-cached HTTP
`Date` headers and WebSocket `pong` timestamps) rather than raw workstation
browser time, re-evaluating as soon as a server clock sample arrives so a fast
or slow browser clock cannot trigger false estate-wide staleness. Published
releases through `v6.10.0` do not yet include this server-clock anchoring and
still compare timestamps against the browser clock. When there is more than one
network, a coloured mark beside a tile matches the dot on its network's pill.

Patrol's mark at the bottom right of a tile means [Patrol](AI.md) looks after it.
The mark is fainter where Patrol only makes its regular checks and stronger where
you gave it an instruction. An amber dot means something needs you. When Patrol
finishes looking at everything, the marks light up one after the other, unless
your device asks for less motion. Saved images leave the mark out.

- **Hover or focus** a tile to spotlight it and its connected peers (softly
  dimming unrelated tiles) and show its details in the **bottom inspector bar**.
  The inspector bar swaps into the footer legend's exact footprint so the map
  never shifts or covers neighbouring tiles, host headers or connection arcs.
  Where the map is taller than the window, the legend and the inspector bar
  stay at the foot of the window as you scroll, so what a tile is reads beside
  it and not screens below. On a phone the legend is at the foot of the page.
  It places high-priority anomalies (active alert reasons, `DEGRADED`, ZFS
  errors, unhealthy disks, link down or busy, certificate warnings, and
  elevated CPU, memory, temperature or storage thresholds) ahead of telemetry
  so warnings stay visible on narrower desktop screens, alongside what the tile
  is, which host it runs on (`On ...`), its address, published ports (Docker,
  Docker Swarm, TrueNAS apps and Kubernetes Services), Docker user-defined
  networks, what it is connected to, and collected metrics (CPU, memory,
  uptime, pending updates, last backup age, host temperature, physical disk
  summary and health, ZFS pool state and rebuild or error warnings, live
  network and disk throughput, **Peak activity** when a tile is pulsing, check
  protocol and HTTP status with latency, TLS certificate warnings, NIC link
  speed with full-duplex utilization and **Link busy** warnings, link-down
  count and Proxmox firewall status).
  Tiles it is connected to are ringed and joined by static curved connection
  arcs with a subtle halo. For up to six links, the map shows relationship
  labels where they fit without covering tiles or other labels.
- **Hover or focus a network pill** to spotlight every tile on that network in
  the network's colour and read its subnet or VLAN detail, connected count, live
  aggregate throughput, max link speed and any link-down warnings in the bottom
  inspector bar.
- **Click** a tile to open its page, or click a host header to open that host's
  inspector drawer (with active warnings, storage pools and a direct link to
  the host page).
- **With a keyboard**, press `/` to jump straight to **Search map**, `+` or
  `=` to zoom in, `-` to zoom out and `0` to reset zoom (when no drawer or
  input is focused). Tab reaches the map and the arrow keys move between
  tiles. Enter opens a tile or the inspector for a host header or **+N**
  overflow tile. To browse groups and networks, press Home then Up. Use
  Left and Right to choose a heading, Enter to inspect it and Down to
  return to the tiles.
  In the inspector's search field, Escape clears any search text first. Press
  Escape again to close the inspector and return focus to the tile or button
  that opened it. With no search text, one press closes the inspector. On the
  map itself, Escape clears the active inspector bar readout or closes a
  touch card, and Tab again leaves the map.
- **On a touch screen**, the first tap opens a touch card to read the tile and
  the second opens it.
- **Back** returns from a resource to your search, filters and place on the
  map in the same tab. On small screens, Back also retraces the inspector.
  If you opened a network from the list, Back returns to the list first.
  Close the inspector to return straight to the map. Opening Map from the
  navigation starts a fresh visit.

The map fits the window. A long name is written out, on a wider tile or
on two lines, wherever that leaves the map nearly as large. Where it would
not, the name is cut short, and hovering the tile reads it whole. When there
is too much to name, the map switches to icons alone. **Detailed** and
**Compact** let you choose for yourself. In Compact, a Proxmox guest without
an app logo shows its VM or container number when it fits. **Hide names**
removes these numbers.

On a window too short to show the map at a size you can read, such as a
laptop's, the map is drawn larger and the page scrolls. The page is kept
as short as a readable map allows. An estate too large to read within a
few screens stays on one, as an overview to zoom into.

On a phone the map is drawn at full size in one column and the page
scrolls, so every tile is big enough to tap and every label to read. It
opens with icons alone. **Detailed** adds names. Tap **Traffic** for the
busiest resources. The other summaries wrap onto another line when needed.

## Search, filter, inspect and zoom

Large estates can hold hundreds of guests, containers and networks. The map
toolbar and drawers let you find any resource without leaving the map. On wide
screens (1024 px and up), drawers open in a docked inspector on the right and
the map stays visible beside it. On smaller screens they slide over the map.

- **Search map** filters across every monitored resource, including items
  folded into a **+N** tile or switched-off summary. Matching items appear
  directly on the map with a count bar above it.
- **N need attention** beside the title is a filter button. Click it to show
  only critical and degraded resources, and click it again (or choose **Clear
  filters**) to return to the full estate. The count follows the status dots.
  A healthy host can still have an unused network port with no link. Open
  the host to see those details. **View alerts** appears when Pulse has
  an active alert for that host.
- **Estate live traffic pill** appears beside the title whenever combined
  network throughput across the estate reaches at least 10 KB/s or a workload
  is actively reading or writing disk I/O (highlighting the single busiest
  workload as `Busiest: ...` when one stands out, or `Network: <speed>` for
  aggregate network traffic). When no fresh samples have arrived recently, a
  `Last sample <age>` pill replaces live traffic. Click the traffic pill to open
  the **Live traffic** drawer and inspect the busiest talkers across every
  group, sorted by throughput by default (or switch to **Attention**). Click
  **Filter map** inside that drawer to narrow the whole map to active talkers
  (showing a removable **Active traffic** chip in the filter bar), and click
  **Show all** or clear the chip to return to the full estate.
- **Published & routed** appears beside the title whenever
  reverse-proxied hostnames (Traefik, Caddy or Kubernetes Ingress) or published
  ports (Docker, Swarm, TrueNAS apps or Kubernetes Services) exist on the map.
  Click it to open the **Published & routed** drawer, filter between **Proxied**
  and **Published ports**, search hostnames or ports, and jump straight to any
  service. A port marked **host only** has only loopback bindings reported
  for that port number. A published port or route alone does not tell you
  whether the service is reachable from the internet.
- **Networks summary (`N networks`) pill** appears beside the title whenever
  two or more networks are detected. Click it to open the **All networks**
  drawer with proportional throughput bars and one-click **Filter** buttons to
  isolate any network directly on the map.
- **Group and network drawers** open when you click a **+N** overflow tile,
  a box header, or any network pill (including the **+N more** networks
  pill). Each drawer sorts items needing attention first, lets you switch
  to sorting by **Traffic** when live throughput is present, lets you search
  and filter by status, opens any item directly, and lets you filter the whole
  map to one network.
- **Zoom and pan** controls (`-`, percentage reset, `+`, or Ctrl/Cmd with the
  scroll wheel) appear on tablet and desktop screens and zoom into dense maps
  up to 400%. While zoomed in, drag the map to pan around and click **Fit** (or
  the zoom percentage) to reset.

## Live traffic and network details

Pulse surfaces real network telemetry it already collects across your estate:

- **Live traffic** in the toolbar is on by default. When enabled, active tiles
  and network pills carrying at least 10 KB/s get a subtle accent highlight, a
  2px proportional bottom traffic bar, and a live throughput readout. Active
  connectors scale their flow speed smoothly with real throughput (with a soft
  glow above 5 MB/s), and spiking services pulse gently so bursts stand out
  without hovering. On an estate where many services are busy at once, only the
  twelve busiest pulse: marking them all would point at nothing.
  Click **Live traffic** to turn highlights and motion off at any time.
- **Elevated load cues and proportional storage bars** stay quiet when
  resources are calm and add a thin top heat strip only when a host or workload
  crosses 75% CPU or memory (or 75 °C on a host, turning red at 90% or 85 °C).
  Inline storage pool bars scale their track width smoothly by total capacity so
  multi-terabyte arrays read as larger than small boot volumes while keeping
  usage percentages clear.
- **Estate live traffic summary and Top Talkers** aggregate throughput across
  workloads and standalone hosts without double-counting Proxmox hosts
  alongside their guests. Click the speed pill beside the title to open the
  **Live traffic** drawer, jump straight to the busiest resources, or click
  **Filter map** to isolate active talkers directly on the map.
- **Network throughput** appears on active tiles (in **Detailed** mode, while
  preserving stated connection captions such as `via` a container, a Traefik
  or Caddy hostname, or a Kubernetes Ingress hostname), on active network
  pills and their inspector-bar readouts, in tile inspector readouts and touch
  cards (`Net ↓ ... ↑ ...`), and on rows and network summaries in the
  inspector. Inside group and network drawers, switch the sort toggle
  from **Attention** to **Traffic** to bring the busiest talkers to the top.
- **Published ports and Kubernetes Ingress routes** appear in the inspector bar,
  touch cards and drawer rows (`Published ...`) for Docker containers, Docker
  Swarm services, TrueNAS apps and Kubernetes `NodePort` or `LoadBalancer`
  Services (matched strictly by pod label selectors in the same cluster and
  namespace, without exposing external IPs). Kubernetes Ingresses linked to a
  pod's matching Service surface their hostnames directly under the pod tile and
  on hover (`Ingress: ...`). Enabling **Hide names** strips Ingress hostnames
  while keeping numeric ports.
- **Docker user-defined networks** appear in the inspector bar, touch cards and
  drawer rows (`Docker net: ...`), omitting default Docker bridges such as
  `bridge` and `host`. Enabling **Hide names** strips user-defined Docker
  network names from both the page and saved images.
- **Check protocol, HTTP status, latency and TLS certificate warnings** appear
  on monitored router, switch and access point tiles in **Ways in**, in the
  inspector bar and touch cards (such as `HTTPS 200 · 14 ms`), and in drawer
  rows. Expiring, expired, invalid or untrusted certificates also surface as
  warning or danger badges in drawer rows.
- **NIC link speed, full-duplex utilization and link state** appear in
  the inspector bar, touch cards, drawer rows and network summaries (for
  example `10G link`, `1G link (88%)`, a **Link busy** warning when peak rx or
  tx throughput reaches at least 80% of link speed, and a **Link down**
  count for disconnected ports on an online host). A network shows
  the fastest reported link on that network. Pulse uses the interface's
  address to match it to a network. A spare port with no address stays in
  the host details. Sub-1% utilization is omitted so idle links stay uncluttered.
- **Proxmox NIC firewall flag** appears as **NIC firewall flag** in the
  inspector bar and touch cards and as a **NIC firewall** badge in drawer rows
  when a Proxmox guest interface has its firewall flag enabled (it does not
  claim active firewall rules).

Live traffic motion only appears where Pulse actually collects traffic. Idle
resources, unmonitored hops, configured relationship arcs, and the Internet
connector never display fabricated motion. If your operating system requests
reduced motion, connector and pulse animations stop automatically while static
traffic highlights and hover arcs remain visible.

## How Pulse recognises an app

Pulse knows more than 150 self-hosted apps, such as Jellyfin, Home Assistant
and Traefik, from a container's image or a guest's name. A recognised app
gets its logo and goes in the box for what it does. A number on the end does
not matter: `pihole2` and `pihole-2` are both Pi-hole. A helper such as
`redis_exporter` or `gitlab-runner` is not taken for the app it works with.

Anything else shows its initials and goes in **Other**. A Proxmox tag such as
`media`, `monitoring`, `database`, `security` or `dev` puts a guest in that
box without renaming it.

## Add your router, switch or access point

Pulse cannot see network gear by itself. An
[availability check](AVAILABILITY.md) puts it on the map, and the check's
**Target type** says what it is.

**Your router.** A gateway nothing monitors is drawn as a dashed tile that
says "not monitored". Click it. The check form opens as a router with the
address filled in. Save it, and you are back on the map with the tile as your
router and a live status.

**Anything else.** Add a check in **Settings → Monitoring → Availability
checks** and choose its type:

| Target type | Where the map draws it |
| --- | --- |
| Router or firewall, Switch, Access point | In **Ways in**, as that device |
| Website or service, Machine or server, Other device | In **Checks** |

The type decides, not the name. When a check's name says what it is ("Core
switch"), or its address is exactly a monitored machine's default gateway,
the form offers the matching type. Nothing changes until you choose it. To
move a check on the map, change its type.

Click a check's tile to open that check.

## Connections

The map draws no permanent lines between tiles. Connections are written under
tiles and drawn as curved arcs with ringed endpoints on hover or keyboard
focus (up to 16 arcs at once so dense hosts stay readable, while all linked
targets remain ringed):

- a container that uses another container's network, such as a download
  client behind a VPN container, reads "via" that container, and they are
  drawn side by side in the box most of them belong in,
- a container routed by Traefik or Caddy Docker Proxy (`caddy` labels) shows
  the hostname it answers on and links to its proxy container,
- a Kubernetes pod exposed by a matching Service and Ingress shows its Ingress
  hostname under the tile and lists the route on hover,
- an availability check linked to a monitored resource connects to that
  resource on hover and names the check and latency on the resource's card,
- a machine's default gateway (including an unmonitored dashed gateway tile)
  and DNS server name the machines that use them and arc to those machines on
  hover,
- a machine's hover counts what it runs by kind, such as "Media 5 ·
  Monitoring 4", and rings every one of them and its storage,
- a backup target or PBS backup pool names the hosts and guests it backs up,
  and each host or guest names the targets it backs up to,
- a guest is joined to the pool its data is on, and to the pool a share or
  folder it mounts is on, such as a media server that mounts a NAS array,
- Docker containers sharing a named volume, a non-system host bind mount, a
  host storage pool path, or a Compose stack / private network database or
  broker are joined on hover,
- Linux hosts running the Pulse agent passively match established internal
  TCP peers from `/proc/net/tcp` and `/proc/net/tcp6` against other monitored
  Pulse resources only (public internet and loopback addresses are discarded
  on the host before sending),
- host GPU telemetry and Docker/Proxmox hardware accelerators (`GPU`, `iGPU`,
  `TPU`, `NPU`, `PCIe`) appear automatically as badges on hosts and workloads.

Gateways, DNS servers, passive internal peer links and shared container
networks come from the Pulse agent, so keep agents on the same release as the
server.

A mount has no name that says where it comes from, so Pulse matches it by
size: it is joined to a pool only when they are at least 1% full, the same size
and as full to within a twentieth of a percent, and only one pool fits. Two
copies of the same data on identical disks look the same to it. When guests
mount the same filesystem and no pool Pulse monitors holds it, each says which
others share it. A backup target found the same way on a monitored pool says it
is stored there.

## Share a picture

**Save image** downloads the map as a picture. Turn on **Hide names** first
to replace every name, address and network name with a stand-in such as
"Proxmox 2" or "Container 14". Recognised apps keep the app's own name, which
says what you run and nothing about where.

The picture has the detail the page has, rendered as a clean static image
without traffic animations. The header includes the latest sample time in
UTC when available and warns about stale readings. A filtered picture shows
the filters and how many resources matched. It leaves out what you typed
in the search box. A phone opens with icons alone, so choose
**Detailed** first there for a picture with names in it.

The picture is made in your browser. It is not sent to Pulse.

## Privacy, security and trust boundaries

- **No network scanning or packet capture.** The map adds no port scanner, ARP
  sweeper, active network probe or packet capture. Everything on the map is
  derived passively from inventory Pulse already collects (Proxmox, Docker,
  Kubernetes, TrueNAS, VMware, PBS, PMG and host agents) plus availability
  checks you explicitly configure.
- **Host-side filtering for passive peer links.** On Linux hosts running the
  Pulse agent, established internal TCP sockets from `/proc/net/tcp` and
  `/proc/net/tcp6` are filtered on the host before sending. Loopback and public
  internet addresses are discarded, and only peers matching other resources
  monitored by your Pulse instance are linked.
- **No extra agent privileges and no external uploads.** The map requires no
  additional agent capabilities or credentials. Layout, hover inspection and
  PNG/SVG export all run locally in your browser, and nothing on the map leaves
  your Pulse instance.
- **Same authentication, RBAC and organisation isolation.** The map page,
  `GET /api/agent/topology`, `pulse topology` and MCP `get_topology` enforce
  the same session or API token authentication, `monitoring:read` scope and
  per-organisation isolation as the rest of Pulse. Non-admin users only see
  resources visible to their organisation and are not shown admin settings
  shortcuts.
- **Explicit evidence levels.** The live topology graph tags every edge as
  `observed` (directly reported telemetry such as parent host, storage
  consumers, passive internal sockets, gateways and DNS), `configured`
  (declared routes and mounts such as Traefik, Caddy Docker Proxy, Kubernetes
  Ingress, Docker volumes or availability checks), or `inferred` (heuristics
  such as filesystem-size mount matching or same-stack data backend links).
  Unmonitored gateways appear as dashed tiles rather than guessed devices.
- **Fail-closed anonymisation for sharing.** Turning on **Hide names** in the
  UI replaces hostnames, addresses, clusters and network names and suppresses
  resource links before exporting an image. Requesting `anonymize=true` (API or
  MCP) or `--anonymize` (CLI) applies strict allowlist redaction to nodes,
  networks, edges, exposures and error messages, refusing to return output if
  redaction is not confirmed.

## API, CLI and MCP access

The live topology graph is also available as a read-only surface behind
`monitoring:read` authentication:

- **HTTP API:** `GET /api/agent/topology` with optional query filters
  `resourceId`, `platform`, `network`, `relationshipType`, `limit`,
  `summaryOnly` and `anonymize=true`.
- **CLI:** `pulse topology` (JSON or `--format markdown`, with `--resource-id`,
  `--platform`, `--network`, `--relationship-type`, `--limit`,
  `--summary-only` and `--anonymize`).
- **MCP:** `get_topology` in `pulse-mcp`, projected from the agent capability
  manifest with the same filters and fail-closed `anonymize=true` redaction.

## What the map does not show

- The Internet tile is drawn, not monitored, and never shows live traffic
  motion.
- Firewall rules (only whether the Proxmox guest NIC firewall flag is set),
  packet contents, or connections to unmonitored devices.
- Devices with no check and no agent.
