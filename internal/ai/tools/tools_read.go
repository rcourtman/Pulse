package tools

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/rcourtman/pulse-go-rewrite/internal/agentcapabilities"
	"github.com/rcourtman/pulse-go-rewrite/internal/agentexec"
	"github.com/rcourtman/pulse-go-rewrite/internal/ai/safety"
	"github.com/rs/zerolog/log"
)

// registerReadTools registers the read-only pulse_read tool
// This tool is ALWAYS classified as ToolKindRead and will never trigger VERIFYING state
func (e *PulseToolExecutor) registerReadTools() {
	e.registry.registerBuiltin(RegisteredTool{
		Definition: Tool{
			Name:        agentcapabilities.PulseReadToolName,
			Description: `Execute read-only operations on infrastructure (exec, file, find, tail, logs, disk_usage). Rejects write commands. For a full disk or mount, disk_usage with path set to the mount follows the largest folder down in one call and names the folder that holds the space. Agent-routed actions require a command-capable agent; resource_id logs require a supported native log adapter. Use target_host for agent-routed reads, or resource_id for API-backed native resource logs such as supported TrueNAS app-containers. When Pulse has attached resource context, use target_host="current_resource" or resource_id="current_resource" for the attached resource instead of copying redacted identifiers. If the tool reports that the required capability is unavailable, do not retry the same capability; continue with provider evidence already available.`,
			InputSchema: InputSchema{
				Type: "object",
				Properties: map[string]PropertySchema{
					"action": {
						Type:        "string",
						Description: "Read action: exec, file, find, tail, logs, disk_usage",
						Enum:        []string{"exec", "file", "find", "tail", "logs", "disk_usage"},
					},
					"target_host": {
						Type:        "string",
						Description: "For agent-routed reads: hostname to read from (host, system container name, VM name, or current_resource for the attached resource)",
					},
					"resource_id": {
						Type:        "string",
						Description: "For native API-backed resource logs, or current_resource for the attached resource: discovered resource name or canonical resource ID from pulse_query",
					},
					"command": {
						Type:        "string",
						Description: "For exec: one read-only command. Pipes, ;, &&, || and $( ) need approval this tool cannot request, so run each command in its own call",
					},
					"path": {
						Type:        "string",
						Description: "For file/find/tail: the file path or glob pattern. For disk_usage: the mount or directory to size",
					},
					"pattern": {
						Type:        "string",
						Description: "For find: glob pattern to search for",
					},
					"lines": {
						Type:        "integer",
						Description: "For tail: number of lines (default 100)",
					},
					"source": {
						Type:        "string",
						Description: "For logs: 'docker' or 'journal'",
						Enum:        []string{"docker", "journal"},
					},
					"container": {
						Type:        "string",
						Description: "Container name. For logs with source=docker, for exec/file/tail inside a Docker container on target_host, or for native app logs to choose a specific service/container within the app.",
					},
					"unit": {
						Type:        "string",
						Description: "For logs with source=journal: systemd unit name",
					},
					"since": {
						Type:        "string",
						Description: "For logs: time filter (e.g., '1h', '30m', '2024-01-01')",
					},
					"grep": {
						Type:        "string",
						Description: "For logs/tail: filter output by pattern",
					},
				},
				Required: []string{"action"},
			},
		},
		Handler: func(ctx context.Context, exec *PulseToolExecutor, args map[string]interface{}) (CallToolResult, error) {
			return exec.executeRead(ctx, args)
		},
		Governance: ToolGovernance{
			ActionMode:      ToolActionRead,
			ApprovalPolicy:  ToolApprovalScopeOnly,
			ApprovalSummary: "no approval required; write-like commands are rejected",
			Summary:         "Runs read-only infrastructure inspection such as logs, file reads, tails, and safe exec.",
		},
		// Note: RequireControl is NOT set - this is a read-only tool
		// It's available at all control levels including read_only
	})
}

// executeRead routes to the appropriate read handler based on action
func (e *PulseToolExecutor) executeRead(ctx context.Context, args map[string]interface{}) (CallToolResult, error) {
	action, _ := args["action"].(string)
	switch action {
	case "exec":
		return e.executeReadExec(ctx, args)
	case "file":
		return e.executeReadFile(ctx, args)
	case "find":
		return e.executeReadFind(ctx, args)
	case "tail":
		return e.executeReadTail(ctx, args)
	case "logs":
		return e.executeReadLogs(ctx, args)
	case "disk_usage":
		return e.executeReadDiskUsage(ctx, args)
	default:
		return NewErrorResult(fmt.Errorf("unknown action: %s. Use: exec, file, find, tail, logs, disk_usage", action)), nil
	}
}

// executeReadExec executes a read-only command
// This STRUCTURALLY ENFORCES read-only by rejecting non-read commands at the tool layer
func (e *PulseToolExecutor) executeReadExec(ctx context.Context, args map[string]interface{}) (CallToolResult, error) {
	return e.executeFilteredReadExec(ctx, args, "", 0)
}

// executeFilteredReadExec is executeReadExec that shows only the output lines
// matching grepPattern (all when empty), and at most maxLines of them (all
// when 0). Pulse filters the output itself because the agent's policy never
// auto-approves a command with a pipe.
func (e *PulseToolExecutor) executeFilteredReadExec(ctx context.Context, args map[string]interface{}, grepPattern string, maxLines int) (CallToolResult, error) {
	command, _ := args["command"].(string)
	targetHost, _ := args["target_host"].(string)
	resourceRef, _ := args["resource_id"].(string)
	dockerContainer, legacyContainerArg := resolveContainerArg(args)

	if command == "" {
		return NewErrorResult(fmt.Errorf("command is required for exec action")), nil
	}
	targetHost = e.readTargetHost(targetHost, resourceRef)
	if targetHost == "" {
		return NewErrorResult(fmt.Errorf("target_host is required")), nil
	}
	resolvedTargetHost, err := e.resolveCurrentResourceCommandTarget(targetHost)
	if err != nil {
		return NewErrorResult(err), nil
	}
	targetHost = resolvedTargetHost
	if legacyContainerArg {
		return NewErrorResult(fmt.Errorf("app_container is no longer supported; use app-container")), nil
	}

	result, refused := e.runReadOnlyCommand(ctx, targetHost, dockerContainer, command)
	if refused != nil {
		return *refused, nil
	}

	output := result.Stdout
	if result.Stderr != "" {
		if output != "" {
			output += "\n"
		}
		output += result.Stderr
	}

	if redacted, n := safety.RedactSensitiveText(output); n > 0 {
		output = redacted + fmt.Sprintf("\n\n[redacted %d sensitive value(s)]", n)
	}

	if result.ExitCode != 0 {
		return NewTextResult(fmt.Sprintf("Command exited with code %d:\n%s", result.ExitCode, output)), nil
	}

	if output == "" {
		return NewTextResult("Command completed successfully (no output)"), nil
	}
	return NewTextResult(filterOutputLines(output, grepPattern, maxLines)), nil
}

// filterOutputLines keeps the lines of output that match grepPattern without
// regard to case, and at most maxLines of them.
func filterOutputLines(output, grepPattern string, maxLines int) string {
	if grepPattern == "" && maxLines <= 0 {
		return output
	}
	lines := strings.Split(strings.TrimRight(output, "\n"), "\n")
	if grepPattern != "" {
		// \| is how grep spells "or" without -E.
		re, err := regexp.Compile("(?i)" + strings.ReplaceAll(grepPattern, `\|`, "|"))
		if err != nil {
			re = regexp.MustCompile("(?i)" + regexp.QuoteMeta(grepPattern))
		}
		matched := make([]string, 0, len(lines))
		for _, line := range lines {
			if re.MatchString(line) {
				matched = append(matched, line)
			}
		}
		if len(matched) == 0 {
			return fmt.Sprintf("No lines matched %q in the %d lines read.", grepPattern, len(lines))
		}
		lines = matched
	}
	if maxLines > 0 && len(lines) > maxLines {
		return strings.Join(lines[:maxLines], "\n") + fmt.Sprintf("\n\n[first %d of %d lines]", maxLines, len(lines))
	}
	return strings.Join(lines, "\n")
}

// runReadOnlyCommand runs one command on targetHost (inside dockerContainer
// when it is set) after every pulse_read gate: sensitive paths, the read-only
// classifier, routing and resolved-resource checks, and the agent's own
// approval policy. It returns the agent's raw result, or the tool result that
// refused it. Output is not redacted here; callers redact what they show.
func (e *PulseToolExecutor) runReadOnlyCommand(ctx context.Context, targetHost, dockerContainer, command string) (*agentexec.CommandResultPayload, *CallToolResult) {
	refuse := func(r CallToolResult) (*agentexec.CommandResultPayload, *CallToolResult) {
		return nil, &r
	}

	// Credential files, credential databases and process environments stay
	// out of model context.
	if blocked, reason := safety.CommandTouchesSensitivePath(command); blocked {
		return refuse(sensitiveCommandBlocked(reason))
	}

	// STRUCTURAL ENFORCEMENT: Reject non-read-only commands at the tool layer
	// This is enforced HERE, not in the model's prompt
	// Uses ExecutionIntent: ReadOnlyCertain and explicitly inspected
	// ReadOnlyConditional commands are allowed; WriteOrUnknown is rejected.
	intentResult := ClassifyExecutionIntent(command)
	if intentResult.Intent == IntentWriteOrUnknown {
		hint := GetReadOnlyViolationHint(command, intentResult)
		alternative := "Write operations require the governed control path"

		details := map[string]interface{}{
			"command":     truncateCommand(command, 100),
			"reason":      intentResult.Reason,
			"hint":        hint,
			"alternative": alternative,
		}

		if niBlock := intentResult.NonInteractiveBlock; niBlock != nil {
			details["category"] = niBlock.Category
			details["policy_boundary"] = "pulse_read only accepts bounded, non-interactive, read-only commands."
		}

		return refuse(NewToolResponseResult(NewToolBlockedError(
			"READ_ONLY_VIOLATION",
			fmt.Sprintf("Command '%s' is not read-only. Write operations require the governed control path.", truncateCommand(command, 50)),
			details,
		)))
	}

	// Validate routing context - block if targeting a Proxmox host when child resources exist
	// This prevents accidentally reading from the host when user meant to read from an LXC/VM
	routingResult := e.validateRoutingContext(targetHost)
	if routingResult.IsBlocked() {
		return refuse(NewToolResponseResult(routingResult.RoutingError.ToToolResponse()))
	}

	// Validate resource is in resolved context
	// For read-only exec, we allow if ANY resource has been discovered in the session
	validation := e.validateResolvedResourceForExec(targetHost, command, true)
	if validation.IsBlocked() {
		return refuse(NewToolResponseResult(validation.StrictError.ToToolResponse()))
	}

	// Resolve target to the correct agent and routing info (with full provenance)
	routing := e.resolveTargetForCommandFull(targetHost)
	if routing.AgentID == "" {
		return refuse(unavailableCommandConnection(targetHost, routing))
	}
	if e.commandTargetUsesBSDOptions(routing, dockerContainer) && safety.CommandReadsProcessEnvironment(command, true) {
		return refuse(sensitiveCommandBlocked("ps -e and -E print process environments on this target; use ps -A or ps aux"))
	}

	// Build command (with optional Docker wrapper)
	execCommand := command
	if dockerContainer != "" {
		// Validate container name
		if !isValidContainerName(dockerContainer) {
			return refuse(NewErrorResult(fmt.Errorf("invalid container name")))
		}
		execCommand = fmt.Sprintf("docker exec %s sh -c %s", shellEscape(dockerContainer), shellEscape(command))
	}

	log.Debug().
		Str("command", truncateCommand(command, 100)).
		Str("target", targetHost).
		Str("agent", routing.AgentID).
		Str("agent_host", routing.AgentHostname).
		Str("target_type", routing.TargetType).
		Str("target_id", routing.TargetID).
		Str("transport", routing.Transport).
		Str("resolved_kind", routing.ResolvedKind).
		Msg("[pulse_read] Executing read-only command")

	result, err := e.agentServer.ExecuteCommand(ctx, routing.AgentID, agentexec.ExecuteCommandPayload{
		Command:    execCommand,
		TargetType: routing.TargetType,
		TargetID:   routing.TargetID,
	})
	if err != nil {
		if errors.Is(err, agentexec.ErrCommandRequiresApproval) {
			return refuse(approvalRequiredBlocked(command))
		}
		return refuse(NewErrorResult(fmt.Errorf("command execution failed: %w", err)))
	}
	if result == nil {
		return refuse(NewErrorResult(fmt.Errorf("command execution failed: no result from agent")))
	}
	return result, nil
}

// WildcardRefusalHint is what a refused wildcard should be asked as instead.
// On 13 November 2026 Patrol's `du -sh /mnt/nvr/*` was refused, and with no
// other form offered it sized three folders by name and stopped one level
// above the folder that had filled the disk. Naming the directory passes the
// same policy and answers the same question. The suggested form looks three
// levels down in one call: a replay with a two-level form spent its last
// evidence call one folder above the answer. It has no pipe, because the
// agent's command policy never auto-approves a compound command, and a
// replay that suggested `| sort -rh | head -20` spent four calls on
// "command requires approval". Since 15 November 2026 it points at
// disk_usage, which does the whole drill-down in one call.
const WildcardRefusalHint = "Name the directory instead of using a wildcard. For folder sizes, " +
	"call pulse_read with action disk_usage and the directory as path: it follows the largest folder " +
	"down in one call. For a listing, use `ls -la <directory>`."

// SingleCommandHint tells the model what pulse_read can run without approval.
// It never sends an approval, so a command the agent's policy will not
// auto-approve fails every time. On 13 November 2026 Patrol's piped and
// chained `du` reads drew a bare "command requires approval" three times in
// one investigation, which then ran out of evidence calls.
const SingleCommandHint = "pulse_read runs a command only when the agent auto-approves it, and it cannot ask for approval. " +
	"Piped, chained or substituted commands (|, ;, &&, ||, $( )) always need approval. Run each part as its own " +
	"command: for folder sizes, action disk_usage with the directory as path, or `du -xh -d 3 <directory>`, " +
	"instead of piping du into sort or head."

// DiskFreePathHint says which df forms the agent auto-approves. GNU df opens
// every path it is given, which arms a watchdog or rewinds a tape when the
// path is, or links to, such a device, so the agent's policy only approves
// paths that can be nothing but a directory or a disk.
const DiskFreePathHint = "df opens every path it is given, so the agent runs it without approval only for a directory " +
	"written with a trailing slash, `df -h <directory>/`, or a disk such as /dev/sda1. " +
	"`df -h` on its own reports every mounted filesystem."

func approvalRequiredBlocked(command string) CallToolResult {
	hint := SingleCommandHint
	if strings.HasPrefix(command, "df ") && !strings.ContainsAny(command, "|;&$`") {
		hint = DiskFreePathHint
	}
	return NewToolResponseResult(NewToolBlockedError(
		"APPROVAL_REQUIRED",
		fmt.Sprintf("Command '%s' needs approval, which pulse_read cannot request.", truncateCommand(command, 50)),
		map[string]interface{}{
			"hint":            hint,
			"policy_boundary": "pulse_read runs only commands the agent's policy auto-approves.",
		},
	))
}

func sensitiveCommandBlocked(reason string) CallToolResult {
	details := map[string]interface{}{
		"reason":          reason,
		"policy_boundary": "Credential files and process environment values cannot be read through AI tools.",
	}
	switch reason {
	case safety.ReasonPatternCanMatchCredentialFile, safety.ReasonPatternCanMatchSecretsDirectory:
		details["hint"] = WildcardRefusalHint
	}
	return NewToolResponseResult(NewToolBlockedError(
		"SENSITIVE_COMMAND",
		fmt.Sprintf("Refusing to run command that touches sensitive paths (%s).", reason),
		details,
	))
}

// commandTargetUsesBSDOptions reports whether ps on the target may read -e
// and -E as "show the environment", as on macOS and FreeBSD. Linux containers
// never do. A VM guest's operating system is not known here, so Linux guests
// lose ps -ef and ps -eo too; ps -A and ps aux give the same listing.
func (e *PulseToolExecutor) commandTargetUsesBSDOptions(routing CommandRoutingResult, dockerContainer string) bool {
	if dockerContainer != "" {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(routing.TargetType)) {
	case "container":
		return false
	case "vm":
		return true
	}
	if e.agentServer == nil {
		return true
	}
	for _, agent := range e.agentServer.GetConnectedAgents() {
		if agent.AgentID == routing.AgentID {
			platform := strings.ToLower(strings.TrimSpace(agent.Platform))
			return platform != "linux" && platform != "windows"
		}
	}
	return true
}

// executeReadFile reads a file's contents
func (e *PulseToolExecutor) executeReadFile(ctx context.Context, args map[string]interface{}) (CallToolResult, error) {
	path, _ := args["path"].(string)
	targetHost, _ := args["target_host"].(string)
	resourceRef, _ := args["resource_id"].(string)
	dockerContainer, legacyContainerArg := resolveContainerArg(args)

	if path == "" {
		return NewErrorResult(fmt.Errorf("path is required for file action")), nil
	}
	targetHost = e.readTargetHost(targetHost, resourceRef)
	if targetHost == "" {
		return NewErrorResult(fmt.Errorf("target_host is required")), nil
	}
	resolvedTargetHost, err := e.resolveCurrentResourceCommandTarget(targetHost)
	if err != nil {
		return NewErrorResult(err), nil
	}
	targetHost = resolvedTargetHost
	if legacyContainerArg {
		return NewErrorResult(fmt.Errorf("app_container is no longer supported; use app-container")), nil
	}

	// Validate path is absolute
	if !strings.HasPrefix(path, "/") {
		return NewErrorResult(fmt.Errorf("path must be absolute (start with /)")), nil
	}

	// Note: routing validation is done inside executeFileRead
	// Use the existing file read implementation
	return e.executeFileRead(ctx, path, targetHost, dockerContainer)
}

// executeReadFind finds files by pattern
func (e *PulseToolExecutor) executeReadFind(ctx context.Context, args map[string]interface{}) (CallToolResult, error) {
	pattern, _ := args["pattern"].(string)
	path, _ := args["path"].(string)
	targetHost, _ := args["target_host"].(string)
	resourceRef, _ := args["resource_id"].(string)

	if pattern == "" && path == "" {
		return NewErrorResult(fmt.Errorf("pattern or path is required for find action")), nil
	}
	targetHost = e.readTargetHost(targetHost, resourceRef)
	if targetHost == "" {
		return NewErrorResult(fmt.Errorf("target_host is required")), nil
	}
	resolvedTargetHost, err := e.resolveCurrentResourceCommandTarget(targetHost)
	if err != nil {
		return NewErrorResult(err), nil
	}
	targetHost = resolvedTargetHost

	// Use pattern if provided, otherwise use path as the pattern
	searchPattern := pattern
	if searchPattern == "" {
		searchPattern = path
	}

	// Extract directory and filename pattern
	if pattern != "" && !strings.HasPrefix(pattern, "/") && strings.HasPrefix(path, "/") {
		searchPattern = strings.TrimRight(path, "/") + "/" + pattern
	}
	dir := "/"
	filePattern := searchPattern
	if lastSlash := strings.LastIndex(searchPattern, "/"); lastSlash >= 0 {
		dir = searchPattern[:lastSlash+1]
		filePattern = searchPattern[lastSlash+1:]
	}
	if !strings.HasPrefix(dir, "/") {
		return NewErrorResult(fmt.Errorf("the directory to search must be absolute (start with /)")), nil
	}
	if dir = strings.TrimRight(dir, "/"); dir == "" {
		dir = "/"
	}

	result, refused := e.runReadOnlyCommand(ctx, targetHost, "", findCommand(dir, filePattern))
	if refused != nil {
		return *refused, nil
	}

	// find exits with an error when it may not enter one folder, so what it
	// did find is still the answer.
	found := strings.TrimRight(result.Stdout, "\n")
	problems := strings.TrimSpace(result.Stderr)
	var output string
	switch {
	case found != "":
		output = filterOutputLines(found, "", findMaxResults)
		if problems != "" {
			output += fmt.Sprintf("\n\nfind could not read %d path(s) (for example permission denied).", strings.Count(problems, "\n")+1)
		}
	case problems != "" || result.ExitCode != 0:
		output = fmt.Sprintf("No files found. find exited with code %d:\n%s", result.ExitCode, filterOutputLines(problems, "", findMaxResults))
	default:
		output = fmt.Sprintf("No files named %q within 3 levels of %s.", filePattern, dir)
	}
	if redacted, n := safety.RedactSensitiveText(output); n > 0 {
		output = redacted + fmt.Sprintf("\n\n[redacted %d sensitive value(s)]", n)
	}
	return NewTextResult(output), nil
}

// findMaxResults is how many paths a find shows.
const findMaxResults = 50

// findCommand builds a find the agent's policy auto-approves: one command,
// with the leading slash of dir outside the quotes, where the policy looks
// for it. -maxdepth prevents runaway searches.
func findCommand(dir, name string) string {
	if !diskUsagePlainPath.MatchString(dir) {
		dir = "/" + shellEscape(strings.TrimPrefix(dir, "/"))
	}
	return fmt.Sprintf("find %s -maxdepth 3 -name %s -type f", dir, shellEscape(name))
}

// executeReadTail tails a file
func (e *PulseToolExecutor) executeReadTail(ctx context.Context, args map[string]interface{}) (CallToolResult, error) {
	path, _ := args["path"].(string)
	targetHost, _ := args["target_host"].(string)
	resourceRef, _ := args["resource_id"].(string)
	lines := intArg(args, "lines", 100)
	grepPattern, _ := args["grep"].(string)
	dockerContainer, legacyContainerArg := resolveContainerArg(args)

	if path == "" {
		return NewErrorResult(fmt.Errorf("path is required for tail action")), nil
	}
	targetHost = e.readTargetHost(targetHost, resourceRef)
	if targetHost == "" {
		return NewErrorResult(fmt.Errorf("target_host is required")), nil
	}
	resolvedTargetHost, err := e.resolveCurrentResourceCommandTarget(targetHost)
	if err != nil {
		return NewErrorResult(err), nil
	}
	targetHost = resolvedTargetHost
	if legacyContainerArg {
		return NewErrorResult(fmt.Errorf("app_container is no longer supported; use app-container")), nil
	}

	// Validate path is absolute
	if !strings.HasPrefix(path, "/") {
		return NewErrorResult(fmt.Errorf("path must be absolute (start with /)")), nil
	}

	// Cap lines to prevent memory issues
	if lines > 1000 {
		lines = 1000
	}
	if lines < 1 {
		lines = 100
	}

	// Build command
	command := fmt.Sprintf("tail -n %d %s", lines, shellEscape(path))

	return e.executeFilteredReadExec(ctx, map[string]interface{}{
		"action":      "exec",
		"command":     command,
		"target_host": targetHost,
		"container":   dockerContainer,
	}, grepPattern, 0)
}

// executeReadLogs reads logs from docker or journalctl
func (e *PulseToolExecutor) executeReadLogs(ctx context.Context, args map[string]interface{}) (CallToolResult, error) {
	source, _ := args["source"].(string)
	source = strings.ToLower(strings.TrimSpace(source))
	targetHost, _ := args["target_host"].(string)
	resourceRef, _ := args["resource_id"].(string)
	resourceRef = strings.TrimSpace(resourceRef)
	container, _ := args["container"].(string)
	unit, _ := args["unit"].(string)
	since, _ := args["since"].(string)
	grepPattern, _ := args["grep"].(string)
	lines := intArg(args, "lines", 100)

	// Cap lines
	if lines > 1000 {
		lines = 1000
	}
	if lines < 1 {
		lines = 100
	}

	if IsCurrentResourceReference(resourceRef) {
		resource, err := e.resolveCurrentResource()
		if err != nil {
			return NewErrorResult(err), nil
		}
		if canonicalQueryTypeForResolvedResource(resource) == "app-container" {
			resourceID := canonicalQueryIDForResolvedResource(resource)
			return e.executeNativeAppContainerReadLogs(ctx, resourceID, container, lines)
		}
		resolvedTargetHost, err := e.commandTargetForResolvedResource(resource)
		if err != nil {
			return NewErrorResult(err), nil
		}
		targetHost = resolvedTargetHost
		resourceRef = ""
	}
	if resourceRef != "" {
		return e.executeNativeAppContainerReadLogs(ctx, resourceRef, container, lines)
	}
	if targetHost == "" {
		return NewErrorResult(fmt.Errorf("target_host is required when resource_id is not provided")), nil
	}
	resolvedTargetHost, err := e.resolveCurrentResourceCommandTarget(targetHost)
	if err != nil {
		return NewErrorResult(err), nil
	}
	targetHost = resolvedTargetHost

	var command string

	// If source is omitted, infer from provided identifiers:
	// - container -> docker logs
	// - otherwise -> journal logs
	if source == "" {
		if container != "" {
			source = "docker"
		} else {
			source = "journal"
		}
	}

	switch source {
	case "docker":
		if container == "" {
			// Graceful fallback: list active docker containers/status when no specific
			// container was provided. This keeps read-only workflows moving instead of
			// trapping the model in repeated argument errors.
			command = "docker ps --format '{{.Names}}\t{{.Status}}'"
			return e.executeFilteredReadExec(ctx, map[string]interface{}{
				"action":      "exec",
				"command":     command,
				"target_host": targetHost,
			}, grepPattern, 20)
		}
		if !isValidContainerName(container) {
			return NewErrorResult(fmt.Errorf("invalid container name")), nil
		}
		command = fmt.Sprintf("docker logs --tail %d %s", lines, shellEscape(container))
		if since != "" {
			command = fmt.Sprintf("docker logs --since %s --tail %d %s", shellEscape(since), lines, shellEscape(container))
		}

	case "journal":
		if unit == "" {
			command = fmt.Sprintf("journalctl -n %d --no-pager", lines)
			if since != "" {
				command = fmt.Sprintf("journalctl --since %s -n %d --no-pager", shellEscape(since), lines)
			}
			break
		}
		command = fmt.Sprintf("journalctl -u %s -n %d --no-pager", shellEscape(unit), lines)
		if since != "" {
			command = fmt.Sprintf("journalctl -u %s --since %s -n %d --no-pager", shellEscape(unit), shellEscape(since), lines)
		}

	default:
		// Unknown source - prefer a safe fallback over hard failure to avoid
		// repeated tool loops caused by minor argument mistakes.
		log.Warn().Str("source", source).Msg("pulse_read logs: unknown source, using journal fallback")
		command = fmt.Sprintf("journalctl -n %d --no-pager", lines)
	}

	return e.executeFilteredReadExec(ctx, map[string]interface{}{
		"action":      "exec",
		"command":     command,
		"target_host": targetHost,
	}, grepPattern, 0)
}

func (e *PulseToolExecutor) executeNativeAppContainerReadLogs(ctx context.Context, resourceRef, container string, lines int) (CallToolResult, error) {
	validation := e.validateResolvedResource(resourceRef, "query", false)
	if validation.IsBlocked() {
		return NewToolResponseResult(validation.StrictError.ToToolResponse()), nil
	}
	if validation.Resource == nil {
		if validation.ErrorMsg != "" {
			return NewErrorResult(fmt.Errorf("%s", validation.ErrorMsg)), nil
		}
		return NewErrorResult(fmt.Errorf("resource '%s' has not been discovered in this session. Resource discovery is required first", resourceRef)), nil
	}
	if validation.ErrorMsg != "" {
		log.Warn().
			Str("resource", resourceRef).
			Str("validation_error", validation.ErrorMsg).
			Msg("[ReadLogs] Continuing with discovered resource despite validation warning")
	}

	resolved := validation.Resource
	if resolved.GetKind() != "app-container" {
		return blockedNativeReadLogsResult(resolved, resourceRef, container, lines), nil
	}
	if !strings.EqualFold(strings.TrimSpace(resolved.GetAdapter()), "truenas") {
		return blockedNativeReadLogsResult(resolved, resourceRef, container, lines), nil
	}
	if e.appContainerReadProvider == nil {
		return NewErrorResult(fmt.Errorf("native app-container read provider is not available")), nil
	}

	resourceName := resolvedResourceDisplayName(resolved)
	readResult, err := e.appContainerReadProvider.ReadLogs(ctx, AppContainerReadRequest{
		OrgID:       e.orgID,
		ResourceID:  strings.TrimSpace(resolved.GetResourceID()),
		ProviderUID: strings.TrimSpace(resolved.GetProviderUID()),
		Name:        resourceName,
		Host:        strings.TrimSpace(resolved.GetTargetHost()),
		Platform:    "truenas",
		Container:   strings.TrimSpace(container),
		Lines:       lines,
	})
	if err != nil {
		return NewErrorResult(err), nil
	}
	if readResult == nil {
		return NewTextResult(fmt.Sprintf("No logs found for app '%s'.", resourceName)), nil
	}

	resourceName = strings.TrimSpace(readResult.Name)
	if resourceName == "" {
		resourceName = resolvedResourceDisplayName(resolved)
	}

	title := fmt.Sprintf("Logs from app '%s'", resourceName)
	if containerName := strings.TrimSpace(readResult.Container); containerName != "" {
		title = fmt.Sprintf("%s (container '%s')", title, containerName)
	}
	if readResult.Lines > 0 {
		title = fmt.Sprintf("%s (last %d lines)", title, readResult.Lines)
	}

	output := strings.TrimSpace(readResult.Output)
	if output == "" {
		return NewTextResult(title + ":\n(no output)"), nil
	}
	return NewTextResult(fmt.Sprintf("%s:\n%s", title, output)), nil
}

func blockedNativeReadLogsResult(resolved ResolvedResourceInfo, resourceRef, container string, lines int) CallToolResult {
	resourceRef = strings.TrimSpace(resourceRef)
	if resolved == nil {
		return NewErrorResult(fmt.Errorf("resource '%s' does not support native logs through pulse_read", resourceRef))
	}

	resourceName := resolvedResourceDisplayName(resolved)
	if resourceName == "" {
		resourceName = resourceRef
	}
	kind := strings.TrimSpace(resolved.GetKind())
	if kind == "" {
		kind = strings.TrimSpace(resolved.GetResourceType())
	}
	adapter := strings.TrimSpace(resolved.GetAdapter())
	canonicalResourceID := strings.TrimSpace(resolved.GetResourceID())
	details := map[string]interface{}{
		"resource_ref":     resourceRef,
		"resource_id":      canonicalResourceID,
		"resource_type":    kind,
		"adapter":          adapter,
		"allowed_actions":  resolved.GetAllowedActions(),
		"native_logs_path": false,
	}

	if kind == "app-container" {
		targetHost := strings.TrimSpace(resolved.GetTargetHost())
		containerName := strings.TrimSpace(container)
		if containerName == "" {
			containerName = resourceName
		}
		if targetHost != "" {
			details["target_host"] = targetHost
			details["container"] = containerName
			details["policy_boundary"] = fmt.Sprintf(
				"App logs on this platform are addressed with target_host=%q and container=%q.",
				targetHost,
				containerName,
			)
			return NewToolResponseResult(NewToolBlockedError(
				ErrCodeActionNotAllowed,
				fmt.Sprintf("Resource %q does not expose native app logs through pulse_read resource_id on adapter %q.", resourceName, adapter),
				details,
			))
		}
	}

	queryType := kind
	if queryType == "" {
		queryType = "resource"
	}
	queryResourceID := canonicalResourceID
	if queryResourceID == "" {
		queryResourceID = resourceRef
	}
	details["query_resource_type"] = queryType
	details["query_resource_id"] = queryResourceID
	details["policy_boundary"] = fmt.Sprintf(
		"Status, alerts, activity, and metrics are addressed with resource_type=%q and resource_id=%q.",
		queryType,
		queryResourceID,
	)
	return NewToolResponseResult(NewToolBlockedError(
		ErrCodeActionNotAllowed,
		fmt.Sprintf("Resource %q does not expose native logs through pulse_read for adapter %q.", resourceName, adapter),
		details,
	))
}

// truncateCommand truncates a command for display/logging
func truncateCommand(cmd string, maxLen int) string {
	if len(cmd) <= maxLen {
		return cmd
	}
	return cmd[:maxLen] + "..."
}

// isValidContainerName validates a container name (alphanumeric, _, -, .)
func isValidContainerName(name string) bool {
	if name == "" {
		return false
	}
	for _, c := range name {
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-' || c == '.') {
			return false
		}
	}
	return true
}
