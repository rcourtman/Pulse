# See everything on one map

The map draws everything Pulse monitors on one screen: how traffic gets in,
what runs, and the storage, backups and hardware underneath. It draws itself
from what Pulse already collects. There is nothing to place by hand.

Open it from the **Map** tab on the left of the navigation bar (or the **Map** button at the top left of the header on narrower screens). In alpha and beta builds that show a **Summary** tab or button there instead, open it and choose **Map**.

## Read the map

| Part | What it shows |
| --- | --- |
| **Ways in** | Reverse proxies, VPNs, DNS, and your router, switches and access points |
| Network pills | Each network, with how many things are on it, link speed and live throughput when active |
| **By host** frames (default) | Each host with its platform or OS badge (`Unraid`, `TrueNAS`, `Podman`, `macOS`, `Linux`, `Windows`, and so on) or version (`PVE`, `PBS`, `TrueNAS`, `K8s`, `Docker`), CPU, RAM, live CPU/memory meters (or link speed when meters are absent), automatically grouped inside cluster containers and containing its guests, runtime sections (`VMS`, `LXCS` / `CONTAINERS`, `DOCKER`, `APPS`, `PODS`), Compose stacks, inline storage pool usage bars and physical `DISKS` summary strip |
| **By role** boxes | Guests and containers grouped by purpose (**Media**, **Monitoring**, **Security**, and so on), with **Storage**, **Backups** and **Hardware** underneath |
| **Checks** | Availability checks on websites, services, machines without an agent and other devices |

Switch between **By host** and **By role** in the toolbar, or in **Options** on a phone. Your browser saves the layout, the density (**Detailed** or **Compact**) and the **Live traffic** choice. **Hide names** and filters reset when you reload the page.

In **By host** view:

- **Guest cards** show the VLAN accent stripe, VM or CT ID, last IPv4 octet, published ports, and live rate or route.
- **Host headers** show the platform and OS, host temperature (highlighted at 75 °C and above), GPU pills, **BUSY** NIC saturation, **DOWN** link counts, short warning pills (`DISK`, `CPU`, `MEMORY`, `SMART`, `REBUILD`, alerts) and a workload count (`guests`, `containers`, `pods`, `apps`, `VMs` or `workloads`). Click a header to open that host's inspector, with its warning reasons, storage pools, workloads and a link to the host page.
- **Physical disks** appear in a `DISKS` summary strip at the foot of the card in **Detailed** mode, on hosts with disk sensors.
- **Storage pool bars** show **REBUILD**, **DEGRADED**, **FAULTED** and `<count> ERR` badges on the affected pool.
- **Connectors** get thicker with the reported NIC speed (`10G`, `2.5G`, `1G`, `100M`). They take the network's colour on a single-network host and turn amber when saturated.

**Save image** exports the layout and active filter you are viewing, with the link-speed key when speeds are collected. On a tablet or phone, or when the map sits inside Summary, open **Options** for **Live traffic**, **Hide names** and **Save image**.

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
clears automatically once fresh telemetry arrives.

The map, its `Last sample <age>` pill and backup ages use the Pulse server's
clock, so a wrong clock on your computer cannot make the whole map look stale.

When there is more than one
network, a coloured mark beside a tile matches the dot on its network's pill.

From `v6.12.0`, Patrol's mark at the bottom right of a tile means
[Patrol](AI.md) looks after it.
The mark is fainter where Patrol only makes its regular checks and stronger where
you gave it an instruction. An amber dot means something needs you. When Patrol
finishes looking at everything, the marks light up one after the other, unless
your device asks for less motion. Saved images leave the mark out.

- **Hover or focus** a tile to see what it connects to. The **bottom inspector bar**
  takes the place of the legend, so the drawing stays still. It puts warnings
  beside the name and lists connections before readings. For example, point
  to a VPN container to see which containers use its network. A long list
  shows three names and how many more share the connection.
  On a desktop the bar stays at the foot of the window while you scroll.
  Select the **Pin details** icon on a resource tile to keep its connections
  highlighted while you move the pointer. The map scrolls just enough to
  show the connected tiles when they fit. Zoom in if the tiles are too small
  to show the pin. Pinning a network provider or reverse proxy shows all its
  connected containers. Choose a container by name to visit it, or
  **Open** to visit the pinned resource. Press Escape to release the pin.
  The details update with the map. Removing the tile or hiding names clears
  the pin.
  Readings can include the host, address, published ports, Docker networks,
  CPU, memory, uptime, updates, backup age, temperature, disk and storage
  health, live traffic, link speed, check latency and certificate warnings.
  Tiles it is connected to are ringed and joined by static curved connection
  arcs with a subtle halo. For up to six links, the map shows relationship
  labels where they fit without covering tiles or other labels.
- **Hover or focus a network pill** to spotlight every tile on that network in
  the network's colour and read its subnet or VLAN detail, connected count, live
  aggregate throughput, max link speed and any link-down warnings in the bottom
  inspector bar.
- **Click** a tile to open its page. A host header opens the host's inspector
  drawer instead. It separates active alerts from other warnings, such as
  a busy link or a storage pool rebuilding. Repeated messages show how many
  alerts share them. Expand either list to see more.
  The workload list has its own count and status filters. If a map filter
  hides workloads, the drawer shows how many remain out of the total.
  In **By host**, the count covers the rows inside the host. Services under
  **Ways in** and **Backups** have their own groups. Switch to **By role**
  to see all the services on a machine grouped by purpose.
  An offline host shows when it last reported, if Pulse has a valid time.
  Pulse hides its load and temperature readings until it reports again.
- **With a keyboard**, press `/` to jump straight to **Search map**, `+` or
  `=` to zoom in, `-` to zoom out and `0` to reset zoom (when no drawer or
  input is focused). Tab reaches the map and the arrow keys move between
  tiles. Enter opens a tile or the inspector for a host header or **+N**
  overflow tile. To browse groups and networks, press Home then Up. Use
  Left and Right to choose a heading, Enter to inspect it and Down to
  return to the tiles. On a resource link, Space pins its details and
  Escape releases them. Tab reaches the pinned details and their controls.
  In the inspector's search field, Escape clears any search text first. Press
  Escape again to close the inspector and return focus to the tile or button
  that opened it. With no search text, one press closes the inspector. On the
  map itself, Escape clears the active inspector bar readout or closes a
  touch card, and Tab again leaves the map.
- **On a touch screen**, tap a resource once to read its warnings, connections
  and readings in a touch card. Tap it again to open its page. A host header
  opens its drawer on the first tap.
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
opens with icons alone. Filtering a small set of results brings back names
where they fit. Open **Options** to choose **Detailed** or **Compact**, toggle
live traffic, hide names or save the picture. Tap **Traffic** or choose
**What is busiest** in **Options** to see the busiest resources.

## Search, filter, inspect and zoom

Large estates can hold hundreds of guests, containers and networks. The map
toolbar and drawers let you find any resource without leaving the map. On wide
screens (1024 px and up), drawers open in a docked inspector on the right and
the map stays visible beside it. On smaller screens they slide over the map.

- **Search map** filters across every monitored resource, including items
  folded into a **+N** tile or switched-off summary. Matching items appear
  directly on the map with a count bar above it. Searching for a container
  that provides a network also finds the containers using it. The count bar
  separates direct matches from those connected containers in both layouts.
- **N need attention** beside the title shows only critical resources and
  warnings. On a map with a **Cards** switch, use **Needs attention** beside
  Search (**Issues** on a phone). Select it again to remove that filter,
  or choose **Clear filters** to return to the whole map.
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
  isolate any network directly on the map. A workload without a reported
  network is included with its host. This applies to the drawer and both
  layouts, even if you are also searching.
- **Group and network drawers** open when you click a **+N** overflow tile,
  a box header, or any network pill (including the **+N more** networks
  pill). Each drawer sorts items needing attention first, lets you switch
  to sorting by **Traffic** when live throughput is present, lets you search
  and filter by status, opens any item directly, and lets you filter the whole
  map to one network.
- **Zoom and pan** on tablet and desktop with the minus and plus buttons,
  or hold Ctrl or Cmd and use the scroll wheel. On a dense overview,
  **Enlarge** takes you straight to a larger view, up to 400%. Drag to pan
  and select **Fit** to see the whole drawing again. Changing the layout,
  detail level or filters fits the new results automatically.

## Live traffic and network details

Pulse surfaces real network telemetry it already collects across your estate:

- **Live traffic** in the toolbar is on by default. When enabled, active tiles
  and network pills carrying at least 10 KB/s get a subtle accent highlight, a
  2px proportional bottom traffic bar, and a live throughput readout. Active
  connectors scale their flow speed smoothly with real throughput (with a soft
  glow above 5 MB/s), and spiking services pulse gently so bursts stand out
  without hovering. On an estate where many services are busy at once, only the
  twelve busiest pulse: marking them all would point at nothing. On a very large
  map, from about 650 tiles, the lines and tiles keep their highlights but hold
  still, because moving them would keep your browser busy all the time.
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

Hover or focus a tile to trace its connections. The lines meet the edges
of tiles and run behind other icons and names. On busy hosts the map draws
up to 16 lines and outlines every connected tile. Short captions under the
tiles keep key relationships visible when the lines disappear.

- A container using another container's network shows the provider's name,
  such as “via gluetun” for a download client behind a VPN. Hover over
  the provider to see the clients. Pin its details to open one of them.
- A container routed by Traefik or Caddy Docker Proxy (`caddy` labels)
  shows the hostname it answers on and links to its proxy container.
- A Kubernetes pod exposed by a matching Service and Ingress shows its Ingress
  hostname under the tile and lists the route on hover.
- A linked availability check and its monitored resource highlight each other.
  The resource lists the check's name and latency.
- A default gateway or DNS server lists the machines that use it. This also
  works for an unmonitored gateway drawn with a dashed outline.
- A machine shows what it runs by group, such as “Media 5 · Monitoring 4”.
  The map outlines its workloads and storage.
- A backup target or PBS backup pool lists the hosts and guests it backs up.
  Each host or guest lists its backup targets.
- A guest connects to its storage pool and the pools behind mounted shares
  or folders. For example, a media server can connect to a NAS array.
- Docker containers highlight each other when they share a named volume,
  a non-system host bind mount, a host storage pool path, or a database or
  broker on a Compose stack or private network.
- Linux hosts running the Pulse agent passively match established internal
  TCP peers from `/proc/net/tcp` and `/proc/net/tcp6` against other monitored
  Pulse resources. The host discards public internet and loopback addresses
  before sending.
- Host GPU telemetry and Docker/Proxmox hardware accelerators (`GPU`, `iGPU`,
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
