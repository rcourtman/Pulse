package pulsecli

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/rcourtman/pulse-go-rewrite/internal/agentcapabilities"
	unified "github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/spf13/cobra"
)

const maxPulseTopologyResponseBytes = 4 << 20

// TopologyDeps provides dependencies for the `pulse topology` CLI command.
type TopologyDeps struct {
	HTTPClient HTTPDoer
	Getenv     func(string) string
}

type topologyCommandOptions struct {
	APIURL           string
	Token            string
	ResourceID       string
	Platform         string
	Network          string
	RelationshipType string
	Anonymize        bool
	SummaryOnly      bool
	Limit            int
	Format           string
}

func newTopologyCmd(deps *TopologyDeps) *cobra.Command {
	opts := topologyCommandOptions{
		Format: "json",
	}

	cmd := &cobra.Command{
		Use:   "topology",
		Short: "Inspect live infrastructure topology and service dependencies",
		Long:  "Fetch Pulse's live infrastructure topology graph (hosts, workloads, networks, exposed routes, and verified dependencies) as JSON or Markdown.",
		Args: func(cmd *cobra.Command, args []string) error {
			if len(args) > 0 {
				return fmt.Errorf("topology does not accept positional arguments (use flags such as --resource-id)")
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			return runTopology(cmd, deps, opts)
		},
	}

	// Never seed --token's flag default from PULSE_API_TOKEN, because pflag
	// prints non-empty defaults in --help output. Resolve the environment
	// fallback at execution time instead.
	cmd.Flags().StringVar(&opts.APIURL, "api-url", "", "Pulse server URL or /api base URL (defaults to PULSE_API_URL or http://127.0.0.1:7655)")
	cmd.Flags().StringVar(&opts.Token, "token", "", "Pulse API token (defaults to PULSE_API_TOKEN)")
	cmd.Flags().StringVar(&opts.ResourceID, "resource-id", "", "Focus on one resource and its direct dependency neighborhood")
	cmd.Flags().StringVar(&opts.Platform, "platform", "", "Filter nodes by platform (proxmox, docker, kubernetes, truenas, vmware, pbs, pmg, host, availability)")
	cmd.Flags().StringVar(&opts.Network, "network", "", "Filter nodes by network ID, VLAN label, or CIDR")
	cmd.Flags().StringVar(&opts.RelationshipType, "relationship-type", "", "Filter edges by relationship type (runs_on, communicates_with, exposed_by, stores_on, protected_by, mounted_to, depends_on, routes_via, checks)")
	cmd.Flags().BoolVar(&opts.Anonymize, "anonymize", false, "Redact hostnames, resource names, IP addresses, network labels, and mount paths")
	cmd.Flags().BoolVar(&opts.SummaryOnly, "summary-only", false, "Return summary counts, networks, and exposed services without full node and edge lists")
	cmd.Flags().IntVar(&opts.Limit, "limit", 0, "Maximum number of nodes to return (1 to 2000; 0 uses server default)")
	cmd.Flags().StringVar(&opts.Format, "format", opts.Format, "Output format: json or markdown")
	cmd.SetFlagErrorFunc(func(cmd *cobra.Command, err error) error {
		return fmt.Errorf("invalid topology flags (use --help to see supported flags)")
	})

	return cmd
}

func topologyGetenv(deps *TopologyDeps, key string) string {
	var getenv func(string) string
	if deps != nil {
		getenv = deps.Getenv
	}
	return cliGetenv(getenv, key)
}

func runTopology(cmd *cobra.Command, deps *TopologyDeps, opts topologyCommandOptions) error {
	format := strings.ToLower(strings.TrimSpace(opts.Format))
	if format == "" {
		format = "json"
	}
	if format != "json" && format != "markdown" && format != "md" {
		return fmt.Errorf("invalid format: use json or markdown")
	}
	if opts.Limit < 0 {
		return fmt.Errorf("invalid limit %d: must be zero or positive", opts.Limit)
	}

	token := strings.TrimSpace(opts.Token)
	if token == "" {
		token = strings.TrimSpace(topologyGetenv(deps, "PULSE_API_TOKEN"))
	}
	if token == "" {
		return fmt.Errorf("api token is required (use --token or PULSE_API_TOKEN)")
	}

	apiURL := strings.TrimSpace(opts.APIURL)
	if apiURL == "" {
		apiURL = strings.TrimSpace(topologyGetenv(deps, "PULSE_API_URL"))
	}
	if apiURL == "" {
		apiURL = defaultPulseAPIURL
	}
	endpoint, err := pulseAPIEndpoint(apiURL, "/agent/topology")
	if err != nil {
		if opts.Anonymize {
			return fmt.Errorf("build topology request failed (details redacted for --anonymize)")
		}
		return err
	}
	query := url.Values{}
	if v := strings.TrimSpace(opts.ResourceID); v != "" {
		query.Set(agentcapabilities.ResourceIDArgumentName, v)
	}
	if v := strings.TrimSpace(opts.Platform); v != "" {
		query.Set("platform", v)
	}
	if v := strings.TrimSpace(opts.Network); v != "" {
		query.Set("network", v)
	}
	if v := strings.TrimSpace(opts.RelationshipType); v != "" {
		query.Set("relationshipType", v)
	}
	if opts.Anonymize {
		query.Set("anonymize", "true")
	}
	if opts.SummaryOnly {
		query.Set("summaryOnly", "true")
	}
	if opts.Limit > 0 {
		query.Set("limit", strconv.Itoa(opts.Limit))
	}
	endpoint.RawQuery = query.Encode()

	req, err := http.NewRequestWithContext(cmd.Context(), http.MethodGet, endpoint.String(), nil)
	if err != nil {
		if opts.Anonymize {
			return fmt.Errorf("build topology request failed (details redacted for --anonymize)")
		}
		return fmt.Errorf("build topology request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set(agentcapabilities.AgentSurfaceHeader, agentcapabilities.AgentSurfacePulseCLI)

	var client HTTPDoer
	if deps != nil {
		client = deps.HTTPClient
	}
	resp, err := cliHTTPClient(client).Do(req)
	if err != nil {
		if opts.Anonymize {
			return fmt.Errorf("topology request failed: transport error (details redacted for --anonymize)")
		}
		return fmt.Errorf("request topology: %w", err)
	}
	defer resp.Body.Close()

	body, err := ReadBoundedHTTPBody(resp.Body, resp.ContentLength, maxPulseTopologyResponseBytes, "topology response")
	if err != nil {
		if opts.Anonymize {
			return fmt.Errorf("read topology response failed (details redacted for --anonymize)")
		}
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		if opts.Anonymize {
			if env, ok := agentcapabilities.DecodeErrorEnvelope(body); ok {
				if safeCode, ok := agentcapabilities.SanitizedAnonymizedErrorCode(env.Error); ok {
					return fmt.Errorf("topology request failed: %d (%s)", resp.StatusCode, safeCode)
				}
			}
			return fmt.Errorf("topology request failed: HTTP %d (error body redacted for --anonymize)", resp.StatusCode)
		}
		return apiStatusError("topology request", resp.Status, body)
	}

	if opts.Anonymize {
		var marker struct {
			Anonymized bool `json:"anonymized"`
		}
		if err := decodeJSONBytes(body, &marker); err != nil {
			return fmt.Errorf("decode topology response failed (details redacted for --anonymize)")
		}
		if !marker.Anonymized {
			return fmt.Errorf("refusing to print topology: --anonymize was requested, but server response did not confirm anonymized=true")
		}
	}

	var snapshot unified.TopologySnapshot
	if err := decodeJSONBytes(body, &snapshot); err != nil {
		if opts.Anonymize {
			return fmt.Errorf("decode topology response failed (details redacted for --anonymize)")
		}
		return fmt.Errorf("decode topology response: %w", err)
	}

	if format == "json" {
		var payload any
		if err := decodeJSONBytes(body, &payload); err != nil {
			if opts.Anonymize {
				return fmt.Errorf("decode topology response failed (details redacted for --anonymize)")
			}
			return fmt.Errorf("decode topology response: %w", err)
		}
		enc := json.NewEncoder(cmd.OutOrStdout())
		enc.SetIndent("", "  ")
		return enc.Encode(payload)
	}

	return writeTopologyMarkdown(cmd.OutOrStdout(), snapshot)
}

func writeTopologyMarkdown(w io.Writer, snap unified.TopologySnapshot) error {
	var b strings.Builder

	title := "# Infrastructure Topology"
	if snap.Anonymized {
		title = "# Infrastructure Topology (Anonymized)"
	}
	b.WriteString(title + "\n\n")
	if !snap.GeneratedAt.IsZero() {
		fmt.Fprintf(&b, "Generated: `%s`\n\n", snap.GeneratedAt.UTC().Format("2006-01-02T15:04:05Z"))
	}
	if snap.Summary.FocusResourceID != "" {
		fmt.Fprintf(&b, "Focus resource: %s\n\n", escapeMDCodeSpan(snap.Summary.FocusResourceID))
	}
	fmt.Fprintf(
		&b,
		"- Nodes: %d (%d hosts, %d workloads, %d storage, %d checks)\n- Networks: %d\n- Dependencies: %d\n- Exposed endpoints: %d\n",
		snap.Summary.NodeCount,
		snap.Summary.HostCount,
		snap.Summary.WorkloadCount,
		snap.Summary.StorageCount,
		snap.Summary.CheckCount,
		snap.Summary.NetworkCount,
		snap.Summary.EdgeCount,
		snap.Summary.ExposedCount,
	)
	if snap.Summary.Truncated {
		fmt.Fprintf(&b, "- Truncated: true (limit %d, total nodes %d, total edges %d)\n", snap.Summary.Limit, snap.Summary.TotalNodeCount, snap.Summary.TotalEdgeCount)
	}

	nodeName := make(map[string]string, len(snap.Nodes))
	for _, n := range snap.Nodes {
		nodeName[n.ID] = n.Name
	}

	if len(snap.Networks) > 0 {
		b.WriteString("\n## Networks\n\n")
		b.WriteString("| Network | Kind | Detail | Members |\n")
		b.WriteString("| --- | --- | --- | --- |\n")
		for _, nw := range snap.Networks {
			detail := nw.CIDR
			if detail == "" {
				detail = nw.Bridge
			}
			if nw.VLAN != nil {
				if detail != "" {
					detail = fmt.Sprintf("%s (VLAN %d)", detail, *nw.VLAN)
				} else {
					detail = fmt.Sprintf("VLAN %d", *nw.VLAN)
				}
			}
			if detail == "" {
				detail = "-"
			}
			count := nw.MemberCount
			if count == 0 {
				count = len(nw.MemberIDs)
			}
			fmt.Fprintf(&b, "| %s | %s | %s | %d |\n", escapeMDLiteral(nw.Label), escapeMDLiteral(nw.Kind), escapeMDLiteral(detail), count)
		}
	}

	if len(snap.Nodes) > 0 {
		b.WriteString("\n## Nodes\n\n")
		b.WriteString("| Name | Type | Platform | Status | Parent | Addresses |\n")
		b.WriteString("| --- | --- | --- | --- | --- | --- |\n")
		for _, n := range snap.Nodes {
			parent := n.ParentName
			if parent == "" {
				parent = "-"
			}
			addrs := "-"
			if len(n.Addresses) > 0 {
				addrs = strings.Join(n.Addresses, ", ")
			}
			fmt.Fprintf(&b, "| %s | %s | %s | %s | %s | %s |\n",
				escapeMDLiteral(n.Name),
				escapeMDLiteral(n.Type),
				escapeMDLiteral(n.Platform),
				escapeMDLiteral(n.Status),
				escapeMDLiteral(parent),
				escapeMDLiteral(addrs),
			)
		}
	}

	if len(snap.Edges) > 0 {
		b.WriteString("\n## Dependencies\n\n")
		b.WriteString("| Source | Relationship | Target | Evidence | Detail | Origin |\n")
		b.WriteString("| --- | --- | --- | --- | --- | --- |\n")
		for _, e := range snap.Edges {
			src := nodeName[e.SourceID]
			if src == "" {
				src = e.SourceID
			}
			dst := nodeName[e.TargetID]
			if dst == "" {
				dst = e.TargetID
			}
			detail := e.Detail
			if detail == "" {
				if len(e.Hosts) > 0 {
					detail = strings.Join(e.Hosts, ", ")
				} else if len(e.Ports) > 0 {
					parts := make([]string, 0, len(e.Ports))
					for _, p := range e.Ports {
						parts = append(parts, strconv.Itoa(p))
					}
					detail = strings.Join(parts, ", ")
				} else {
					detail = "-"
				}
			}
			evidence := e.EvidenceKind
			if evidence == "" {
				evidence = "-"
			}
			fmt.Fprintf(&b, "| %s | %s | %s | %s | %s | %s |\n",
				escapeMDLiteral(src),
				escapeMDCodeSpan(e.Type),
				escapeMDLiteral(dst),
				escapeMDLiteral(evidence),
				escapeMDLiteral(detail),
				escapeMDLiteral(e.Source),
			)
		}
	}

	if len(snap.Exposed) > 0 {
		b.WriteString("\n## Exposed Services\n\n")
		b.WriteString("| Resource | Kind | Proxy | Hosts | Ports |\n")
		b.WriteString("| --- | --- | --- | --- | --- |\n")
		exposed := append([]unified.TopologyExposure(nil), snap.Exposed...)
		sort.Slice(exposed, func(i, j int) bool {
			if exposed[i].ResourceName != exposed[j].ResourceName {
				return exposed[i].ResourceName < exposed[j].ResourceName
			}
			return exposed[i].Kind < exposed[j].Kind
		})
		for _, exp := range exposed {
			proxy := exp.ProxyName
			if proxy == "" {
				proxy = "-"
			}
			hosts := "-"
			if len(exp.Hosts) > 0 {
				hosts = strings.Join(exp.Hosts, ", ")
			}
			ports := "-"
			if len(exp.Ports) > 0 {
				ports = strings.Join(exp.Ports, ", ")
			}
			fmt.Fprintf(&b, "| %s | %s | %s | %s | %s |\n",
				escapeMDLiteral(exp.ResourceName),
				escapeMDLiteral(exp.Kind),
				escapeMDLiteral(proxy),
				escapeMDLiteral(hosts),
				escapeMDLiteral(ports),
			)
		}
	}

	_, err := io.WriteString(w, b.String())
	return err
}

func isBidiControl(r rune) bool {
	return (r >= 0x202A && r <= 0x202E) ||
		(r >= 0x2066 && r <= 0x2069) ||
		r == 0x200E || r == 0x200F || r == 0x061C
}

func stripControlChars(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if r == '\n' || r == '\r' || r == '\t' {
			b.WriteByte(' ')
			continue
		}
		if unicode.IsControl(r) || isBidiControl(r) {
			continue
		}
		b.WriteRune(r)
	}
	return strings.TrimSpace(b.String())
}

func escapeMDCodeSpan(s string) string {
	clean := stripControlChars(s)
	clean = strings.ReplaceAll(clean, "`", "'")
	clean = strings.ReplaceAll(clean, "|", `\|`)
	return "`" + clean + "`"
}

func escapeMDLiteral(s string) string {
	clean := stripControlChars(s)
	replacer := strings.NewReplacer(
		`\`, `\\`,
		`|`, `\|`,
		"`", "\\`",
		`[`, `\[`,
		`]`, `\]`,
		`<`, `\<`,
		`>`, `\>`,
		`*`, `\*`,
		`_`, `\_`,
	)
	return replacer.Replace(clean)
}
