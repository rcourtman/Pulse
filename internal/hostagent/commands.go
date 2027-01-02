package hostagent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/gorilla/websocket"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
	"github.com/rcourtman/pulse-go-rewrite/internal/agentexec"
	"github.com/rcourtman/pulse-go-rewrite/internal/agenttls"
	"github.com/rcourtman/pulse-go-rewrite/internal/operationreceipt"
	"github.com/rcourtman/pulse-go-rewrite/internal/securityutil"
	sshknownhosts "github.com/rcourtman/pulse-go-rewrite/internal/ssh/knownhosts"
	"github.com/rcourtman/pulse-go-rewrite/internal/utils"
	"github.com/rs/zerolog"
)

// safeTargetIDPattern validates Proxmox VM/LXC IDs used by pct/qm exec wrappers.
// These must be numeric to avoid option injection or shell metacharacter abuse.
var safeTargetIDPattern = regexp.MustCompile(`^[0-9]{1,9}$`)

var execCommandContext = exec.CommandContext

// How long the command client waits before retrying after a connection failure.
// Package var so tests can override to avoid long sleeps.
var reconnectDelay = 10 * time.Second

const (
	maxCommandOutputSize = 1024 * 1024
	outputTruncatedMsg   = "\n... (output truncated)"

	// Pulse closes the connection on a message over 1 MiB. This leaves room for
	// the rest of the message around the output.
	maxEncodedCommandOutput = 1024*1024 - 32*1024
)

// qm stops waiting for a guest command after this long and returns only its PID
// unless it is given a longer timeout.
const qmGuestExecDefaultTimeoutSeconds = 30

// How long Wait may block on inherited stdout/stderr pipes after the command
// exits or is killed. Package var so tests can shorten it.
var commandWaitDelay = 5 * time.Second

var (
	reconnectMaxDelay    = 5 * time.Minute
	reconnectJitterRatio = 0.1
	reconnectRandFloat64 = rand.Float64

	// How long an admitted session must stay up for its end to restart the
	// reconnect backoff. Admission alone is not enough: Pulse evicts a session
	// when another agent registers the same identity, so two agents sharing one
	// would otherwise evict each other every reconnectDelay forever, dropping
	// the live session each time. This must stay above reconnectDelay for that
	// loop to back off, and it outlasts the first 30s keepalive so a connection
	// that dies on that ping does not count as healthy.
	healthySessionDuration = time.Minute

	commandApprovalGrantRejectionsTotal = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "pulse_hostagent_command_approval_grant_rejections_total",
		Help: "Total number of approval-required commands rejected by the host agent due to invalid approval grants.",
	}, []string{"reason"})
)

type cappedBuffer struct {
	maxBytes  int
	buf       bytes.Buffer
	truncated bool
}

func newCappedBuffer(maxBytes int) *cappedBuffer {
	return &cappedBuffer{maxBytes: maxBytes}
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	remaining := b.maxBytes - b.buf.Len()
	if remaining <= 0 {
		b.truncated = true
		return len(p), nil
	}

	if len(p) <= remaining {
		_, _ = b.buf.Write(p)
		return len(p), nil
	}

	_, _ = b.buf.Write(p[:remaining])
	b.truncated = true
	return len(p), nil
}

func (b *cappedBuffer) String() string {
	out := b.buf.String()
	if b.truncated {
		return out + outputTruncatedMsg
	}
	return out
}

// CommandClient handles WebSocket connection to Pulse for AI command execution
type CommandClient struct {
	pulseURL                     string
	apiToken                     string
	agentID                      string
	hostname                     string
	platform                     string
	version                      string
	stateDir                     string
	insecureSkipVerify           bool
	caCertPath                   string
	serverFingerprint            string
	deploySSHUser                string
	guestExecAdmission           *guestExecGuard // nil selects the process-wide local guard
	commandPolicy                *agentexec.CommandPolicy
	packageUpdates               *packageUpdateManager
	containerPackages            *containerPackageUpdates
	storageCleanup               *storageCleanupManager
	dockerLifecycle              dockerLifecycleManager
	dockerUpdater                DockerContainerUpdater
	proxmoxGuestLifecycle        *proxmoxGuestLifecycleManager
	proxmoxProxyBaseURLOverrides map[string]string
	proxmoxProxyHTTPClient       *http.Client
	proxmoxProxyDestination      string
	proxmoxProxyFallbackStateDir string
	proxmoxProxyObserver         bool
	proxmoxProxyAllowPlaintext   bool
	proxmoxProxyErrLogMu         sync.Mutex
	proxmoxProxyLastErrLog       map[string]time.Time
	operationReceipts            *operationreceipt.Store
	operationReceiptErr          error
	operationReceiptCloseOnce    sync.Once
	operationReceiptCloseErr     error
	sshKnownHosts                sshknownhosts.Manager
	sshKnownHostsOnce            sync.Once
	sshKnownHostsErr             error
	logger                       zerolog.Logger

	conn   *websocket.Conn
	connMu sync.Mutex
	done   chan struct{}

	// Set before Run; nonpositive values keep the production default. Keep
	// test cadences on the client, not in a global read by old session loops.
	pingInterval time.Duration
	// readTimeout replaces defaultCommandReadTimeout when positive.
	readTimeout time.Duration

	// In-flight command and durable typed-operation requests by request ID, so
	// a server-issued cancel_command can abort the local execution context
	// instead of letting abandoned work run to its full timeout. Mutations that
	// already crossed provider handoff remain indeterminate and are settled by
	// their durable receipt. The server enforces unique in-flight request IDs.
	activeCommandsMu    sync.Mutex
	cancellableRequests map[cancellableRequestKey]*cancellableRequestState

	// actionRunnerOnly is an immutable constructor-selected protocol ceiling.
	// It permits only the closed typed action families and their receipt,
	// preflight, observation, cancellation, and liveness messages.
	actionRunnerOnly bool
	// proxmoxProxyOnly is an immutable constructor-selected protocol ceiling
	// for monitoring-only --enable-proxmox agents. It connects strictly to
	// /api/agent/proxmox-proxy/ws and only handles read-only proxmox_api_proxy
	// queries and pong keepalives.
	proxmoxProxyOnly bool
	// guestStart is the typed containment a collector with commands enabled
	// uses to start a stopped Proxmox guest. Nil on the action runner and on
	// a collector without commands.
	guestStart            *collectorTypedActions
	guestStartRegistered  agentexec.AgentCapabilitiesPayload // what the live session registered with; guarded by connMu
	guestStartRestating   bool                               // the answer has changed since; guarded by connMu
	runtimeRole           string
	actionCapability      string
	healthPath            string
	healthCapabilities    []string
	actionActivationNonce string
	actionHealthWriter    func(bool) error
	// admission is commandClientPending until Pulse first accepts this
	// client's registration (commandClientAdmitted), or until the agent
	// retires it unadmitted under a superseded identity
	// (commandClientSuperseded). Only an unadmitted client may be retired:
	// operations arrive only after registration, so it has accepted none.
	admission atomic.Int32
}

const maxCancellableRequestsPerConnection = 256

type cancellableRequestKey struct {
	connection *websocket.Conn
	requestID  string
}

type cancellableRequestState struct {
	cancel   context.CancelFunc
	canceled bool
	// done closes when the request releases its slot, so a replay of the same
	// request id that arrives while the previous handler is still finishing
	// can wait for it instead of being dropped.
	done chan struct{}
}

func newCancellableRequestState() *cancellableRequestState {
	return &cancellableRequestState{done: make(chan struct{})}
}

// NewCommandClient creates a new command execution client
func NewCommandClient(cfg Config, agentID, hostname, platform, version string) *CommandClient {
	logger := cfg.Logger.With().Str("component", "command-client").Logger()
	stateDir := strings.TrimSpace(cfg.StateDir)
	if stateDir == "" {
		stateDir = defaultStateDir
	}

	receipts, receiptErr := operationreceipt.Open(filepath.Join(stateDir, "operation-receipts.db"), hostOperationReceiptConfig())
	if receiptErr != nil {
		// Without the durable receipt store the agent registers with operation
		// receipt version 0 and Pulse refuses every reviewed action for this
		// host. Surface the real cause loudly; otherwise the only symptom is a
		// misleading "agent is too old" readiness message on the server.
		logger.Warn().Err(receiptErr).Str("state_dir", stateDir).
			Msg("Operation receipt store unavailable — Pulse will refuse reviewed actions for this agent until its state directory is writable")
	}
	var guestStart *collectorTypedActions
	if cfg.EnableCommands {
		guestStart = sharedCollectorTypedActions(stateDir, logger)
	}
	packageUpdates := cfg.packageUpdates
	if packageUpdates == nil && cfg.packageLease != nil && guestStart != nil {
		packageUpdates = newPackageUpdateManager(platform, cfg.packageLease)
		packageUpdates.run = guestStart.runPackageCommand
		packageUpdates.maintenance = cfg.Maintenance
		packageUpdates.logger = logger
		packageUpdates.recordRefresh = recordAPTRefresh
		packageUpdates.needrestartMode = needrestartModeFor(logger)
	}
	return &CommandClient{
		pulseURL:              strings.TrimRight(cfg.PulseURL, "/"),
		apiToken:              cfg.APIToken,
		agentID:               agentID,
		hostname:              hostname,
		platform:              platform,
		version:               version,
		stateDir:              stateDir,
		insecureSkipVerify:    cfg.InsecureSkipVerify,
		caCertPath:            cfg.CACertPath,
		serverFingerprint:     cfg.ServerFingerprint,
		deploySSHUser:         cfg.DeploySSHUser,
		commandPolicy:         agentexec.DefaultPolicy(),
		packageUpdates:        packageUpdates,
		containerPackages:     cfg.containerPackages,
		storageCleanup:        cfg.storageCleanup,
		dockerLifecycle:       newLocalDockerLifecycleManager(cfg.DockerContainerLifecycleOperator),
		dockerUpdater:         cfg.DockerContainerUpdater,
		proxmoxGuestLifecycle: newCollectorProxmoxGuestLifecycleManager(cfg.EnableCommands, guestStart),
		guestStart:            guestStart,
		operationReceipts:     receipts,
		operationReceiptErr:   receiptErr,
		logger:                logger,
		done:                  make(chan struct{}),
		cancellableRequests:   make(map[cancellableRequestKey]*cancellableRequestState),
	}
}

// NewProxmoxProxyClient creates a strictly read-only WebSocket client that
// connects to /api/agent/proxmox-proxy/ws so monitoring-only Proxmox hosts
// (without --enable-commands or agent:exec) can serve GET /api2/json/... polls
// over outbound WSS without opening an operation receipt store or admitting
// any shell or mutating command types.
func NewProxmoxProxyClient(cfg Config, agentID, hostname, platform, version string) *CommandClient {
	logger := zerolog.Nop()
	if cfg.Logger != nil {
		logger = cfg.Logger.With().Str("component", "proxmox-proxy-client").Logger()
	}
	stateDir := strings.TrimSpace(cfg.StateDir)
	if stateDir == "" {
		stateDir = defaultStateDir
	}
	return &CommandClient{
		pulseURL:                strings.TrimRight(cfg.PulseURL, "/"),
		apiToken:                cfg.APIToken,
		agentID:                 agentID,
		hostname:                hostname,
		platform:                platform,
		version:                 version,
		stateDir:                stateDir,
		insecureSkipVerify:      cfg.InsecureSkipVerify,
		caCertPath:              cfg.CACertPath,
		serverFingerprint:       cfg.ServerFingerprint,
		proxmoxProxyOnly:        true,
		proxmoxProxyDestination: "primary",
		logger:                  logger,
		done:                    make(chan struct{}),
		cancellableRequests:     make(map[cancellableRequestKey]*cancellableRequestState),
	}
}

func (c *CommandClient) withProxmoxProxyDestination(destination, fallbackStateDir string, observer, allowPlaintext bool) *CommandClient {
	if c == nil {
		return nil
	}
	destination = strings.TrimSpace(destination)
	if destination == "" {
		destination = "primary"
	}
	c.proxmoxProxyDestination = destination
	c.proxmoxProxyFallbackStateDir = strings.TrimSpace(fallbackStateDir)
	c.proxmoxProxyObserver = observer
	c.proxmoxProxyAllowPlaintext = allowPlaintext
	c.logger = c.logger.With().Str("destination", destination).Logger()
	return c
}

func (c *CommandClient) stopChan() <-chan struct{} {
	c.connMu.Lock()
	defer c.connMu.Unlock()

	if c.done == nil {
		c.done = make(chan struct{})
	}

	return c.done
}

// Message types matching agentexec package
type messageType string

const (
	msgTypeAgentRegister                  messageType = "agent_register"
	msgTypeAgentPing                      messageType = "agent_ping"
	msgTypeCommandResult                  messageType = "command_result"
	msgTypeRegistered                     messageType = "registered"
	msgTypePong                           messageType = "pong"
	msgTypeExecuteCmd                     messageType = "execute_command"
	msgTypeReadFile                       messageType = "read_file"
	msgTypeHostStorageCleanup             messageType = "host_storage_cleanup"
	msgTypeHostStorageCleanupResult       messageType = "host_storage_cleanup_result"
	msgTypeHostUpdate                     messageType = "host_update"
	msgTypeHostUpdateResult               messageType = "host_update_result"
	msgTypeProxmoxGuestLifecycle          messageType = "proxmox_guest_lifecycle"
	msgTypeProxmoxGuestLifecycleResult    messageType = "proxmox_guest_lifecycle_result"
	msgTypeDockerContainerLifecycle       messageType = "docker_container_lifecycle"
	msgTypeDockerContainerLifecycleResult messageType = "docker_container_lifecycle_result"
	msgTypeDockerContainerUpdate          messageType = "docker_container_update"
	msgTypeDockerContainerUpdateResult    messageType = "docker_container_update_result"
	msgTypeDockerContainerObserve         messageType = "docker_container_observe"
	msgTypeDockerContainerObserveResult   messageType = "docker_container_observe_result"
	msgTypeActionPreflight                messageType = "action_preflight"
	msgTypeActionPreflightResult          messageType = "action_preflight_result"
	msgTypeOperationQuery                 messageType = "agent_operation_query"
	msgTypeOperationQueryResult           messageType = "agent_operation_query_result"
	msgTypeDeployPreflight                messageType = "deploy_preflight"
	msgTypeDeployInstall                  messageType = "deploy_install"
	msgTypeDeployCancel                   messageType = "deploy_cancel"
	msgTypeDeployProgress                 messageType = "deploy_progress"
	msgTypeActionProgress                 messageType = "action_progress"
	msgTypeCancelCmd                      messageType = "cancel_command"
)

type wsMessage struct {
	Type      messageType     `json:"type"`
	ID        string          `json:"id,omitempty"`
	Timestamp time.Time       `json:"timestamp"`
	Payload   json.RawMessage `json:"payload,omitempty"`
}

type registerPayload struct {
	AgentID                  string   `json:"agent_id"`
	Hostname                 string   `json:"hostname"`
	Version                  string   `json:"version"`
	Platform                 string   `json:"platform"`
	Tags                     []string `json:"tags,omitempty"`
	Token                    string   `json:"token"`
	RuntimeRole              string   `json:"runtime_role,omitempty"`
	ActionCapability         string   `json:"action_capability,omitempty"`
	OperationReceiptVersion  int      `json:"operation_receipt_version,omitempty"`
	ActionPreflightVersion   int      `json:"action_preflight_version,omitempty"`
	DockerObservationVersion int      `json:"docker_observation_version,omitempty"`
	GuestExecGuardVersion    int      `json:"guest_exec_guard_version,omitempty"`

	// Reported by a collector only. See agentexec.ProxmoxGuestStartProtocolVersion.
	ProxmoxGuestStartVersion     int    `json:"proxmox_guest_start_version,omitempty"`
	ProxmoxGuestStartUnavailable string `json:"proxmox_guest_start_unavailable,omitempty"`
	HostPackageUpdateVersion     int    `json:"host_package_update_version,omitempty"`
	HostPackageUpdateUnavailable string `json:"host_package_update_unavailable,omitempty"`
}

type registeredPayload struct {
	Success bool   `json:"success"`
	Message string `json:"message,omitempty"`
}

type executeCommandPayload struct {
	RequestID     string                          `json:"request_id"`
	Command       string                          `json:"command"`
	ApprovalID    string                          `json:"approval_id,omitempty"`
	ApprovalGrant *agentexec.CommandApprovalGrant `json:"approval_grant,omitempty"`
	TargetType    string                          `json:"target_type"`
	TargetID      string                          `json:"target_id,omitempty"`
	Timeout       int                             `json:"timeout,omitempty"`
	// Trusted is set by the Pulse server when the command originates from a
	// vetted internal subsystem (e.g. the Docker-in-guest checker, whose
	// command catalog is hardcoded in Pulse source). When set, the agent's
	// policy approval gate is bypassed since the command did not come from
	// a user-driven path. PolicyBlock is still enforced.
	Trusted bool `json:"trusted,omitempty"`
}

type commandResultPayload struct {
	RequestID string `json:"request_id"`
	Success   bool   `json:"success"`
	Stdout    string `json:"stdout,omitempty"`
	Stderr    string `json:"stderr,omitempty"`
	ExitCode  int    `json:"exit_code"`
	Error     string `json:"error,omitempty"`
	Duration  int64  `json:"duration_ms"`
}

// cancelCommandPayload is sent by the server when it stops waiting for a
// previously dispatched execute_command request.
type cancelCommandPayload struct {
	RequestID string `json:"request_id"`
}

// Run starts the command client and maintains the WebSocket connection
func (c *CommandClient) Run(ctx context.Context) error {
	stopCh := c.stopChan()
	consecutiveFailures := 0
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-stopCh:
			return nil
		default:
		}

		err := c.connectAndHandle(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}

			if endedHealthySession(err) {
				consecutiveFailures = 0
			}
			consecutiveFailures++
			delay := computeReconnectDelay(consecutiveFailures)

			// Distinguish between transient issues and persistent failures
			// Normal close errors (server restart, reconnection) are expected and logged at debug
			errStr := err.Error()
			isNormalClose := strings.Contains(errStr, "close 1000") ||
				strings.Contains(errStr, "close 1001") ||
				strings.Contains(errStr, "use of closed network connection") ||
				strings.Contains(errStr, "connection reset by peer")

			if c.proxmoxProxyOnly {
				var ended *commandSessionEndedError
				if errors.As(err, &ended) {
					event := c.logger.Warn()
					if isNormalClose {
						event = c.logger.Info()
					}
					event.Err(err).
						Str("pulse_url", c.pulseURL).
						Dur("uptime", ended.uptime).
						Dur("retry_in", delay).
						Msg("Read-only Proxmox proxy channel disconnected, reconnecting")
				} else {
					c.logger.Warn().Err(err).
						Str("pulse_url", c.pulseURL).
						Int("failures", consecutiveFailures).
						Dur("retry_in", delay).
						Msg("Read-only Proxmox proxy connection failed, reconnecting")
				}
			} else if isNormalClose {
				c.logger.Debug().Err(err).Dur("retry_in", delay).Msg("WebSocket closed, reconnecting")
			} else if consecutiveFailures >= 3 {
				c.logger.Warn().Err(err).Int("failures", consecutiveFailures).Dur("retry_in", delay).Msg("WebSocket connection failed repeatedly, reconnecting")
			} else {
				c.logger.Debug().Err(err).Dur("retry_in", delay).Msg("WebSocket connection interrupted, reconnecting")
			}

			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				if !timer.Stop() {
					select {
					case <-timer.C:
					default:
					}
				}
				return ctx.Err()
			case <-stopCh:
				if !timer.Stop() {
					select {
					case <-timer.C:
					default:
					}
				}
				return nil
			case <-timer.C:
			}
		}
	}
}

// commandSessionEndedError is how connectAndHandle reports the end of a session
// that reached the message loop, so Run can tell it from a failed attempt.
type commandSessionEndedError struct {
	uptime time.Duration
	err    error
}

func (e *commandSessionEndedError) Error() string { return e.err.Error() }

func (e *commandSessionEndedError) Unwrap() error { return e.err }

// endedHealthySession reports whether err ended a session that stayed up for
// healthySessionDuration. It reads the session that just ended rather than the
// client's admission state, which stays set for the client's whole life.
func endedHealthySession(err error) bool {
	var ended *commandSessionEndedError
	return errors.As(err, &ended) && ended.uptime >= healthySessionDuration
}

func (c *CommandClient) connectAndHandle(ctx context.Context) error {
	// Build WebSocket URL
	wsURL, err := c.buildWebSocketURL()
	if err != nil {
		return fmt.Errorf("build websocket url: %w", err)
	}
	origin, err := c.buildWebSocketOrigin()
	if err != nil {
		return fmt.Errorf("build websocket origin: %w", err)
	}

	// Decide before dialing what this session will report about starting
	// guests. The probe can take a moment, and Pulse times a registration out.
	c.prepareGuestStart(ctx)

	if c.proxmoxProxyOnly {
		c.logger.Debug().Str("url", wsURL).Msg("Connecting read-only Proxmox proxy channel")
	} else {
		c.logger.Debug().Str("url", wsURL).Msg("Connecting to Pulse command server")
	}

	// Create dialer with TLS config
	effectiveInsecure := c.insecureSkipVerify
	if c.actionRunnerOnly {
		effectiveInsecure, err = effectiveActionRunnerInsecureMode(c.pulseURL, c.insecureSkipVerify, c.caCertPath, c.serverFingerprint)
		if err != nil {
			return fmt.Errorf("validate action-runner websocket TLS mode: %w", err)
		}
	}
	tlsConfig, err := agenttls.NewClientTLSConfig(c.caCertPath, effectiveInsecure, c.serverFingerprint)
	if err != nil {
		return fmt.Errorf("build websocket TLS config: %w", err)
	}

	dialer := websocket.Dialer{
		TLSClientConfig:  tlsConfig,
		HandshakeTimeout: 45 * time.Second,
	}
	headers := http.Header{}
	headers.Set("Origin", origin)

	// Connect
	conn, _, err := dialer.DialContext(ctx, wsURL, headers)
	if err != nil {
		return fmt.Errorf("dial websocket: %w", err)
	}

	c.connMu.Lock()
	c.conn = conn
	c.connMu.Unlock()
	defer c.clearCancellableRequests(conn)

	defer func() {
		// Close first: a writer stuck on a dead connection holds connMu until
		// the close fails its write.
		if closeErr := conn.Close(); closeErr != nil && !errors.Is(closeErr, net.ErrClosed) {
			c.logger.Debug().Err(closeErr).Msg("Failed to close websocket connection")
		}
		c.connMu.Lock()
		c.conn = nil
		c.connMu.Unlock()
	}()

	cancelCloseDone := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			_ = conn.Close()
		case <-cancelCloseDone:
		}
	}()
	defer close(cancelCloseDone)

	// Send registration
	if err := c.sendRegistration(conn); err != nil {
		return fmt.Errorf("send registration: %w", err)
	}

	// Wait for registration response
	if err := c.waitForRegistration(conn); err != nil {
		return fmt.Errorf("registration failed: %w", err)
	}
	if !c.markAdmitted() {
		return errCommandClientSuperseded
	}
	if c.actionRunnerOnly {
		if err := c.persistActionRunnerHealth(false); err != nil {
			return fmt.Errorf("write action-runner health: %w", err)
		}
		if err := c.activateActionRunnerCredential(ctx); err != nil {
			return err
		}
		if err := c.persistActionRunnerHealth(true); err != nil {
			return fmt.Errorf("write activated action-runner health: %w", err)
		}
	}

	if c.proxmoxProxyOnly {
		c.logger.Info().Str("url", wsURL).Str("agent_id", c.agentID).Msg("Connected and registered read-only Proxmox proxy channel")
	} else {
		c.logger.Info().Msg("Connected and registered with Pulse command server")
	}

	// Clear any deadlines that may have been set during handshake
	// The HandshakeTimeout in the Dialer may have set a deadline on the underlying connection
	if err := conn.SetReadDeadline(time.Time{}); err != nil {
		c.logger.Debug().Err(err).Msg("Failed to clear websocket read deadline")
	}
	if err := conn.SetWriteDeadline(time.Time{}); err != nil {
		c.logger.Debug().Err(err).Msg("Failed to clear websocket write deadline")
	}
	if netConn := conn.NetConn(); netConn != nil {
		if err := netConn.SetReadDeadline(time.Time{}); err != nil {
			c.logger.Debug().Err(err).Msg("Failed to clear network read deadline")
		}
		if err := netConn.SetWriteDeadline(time.Time{}); err != nil {
			c.logger.Debug().Err(err).Msg("Failed to clear network write deadline")
		}
	}

	// Start ping loop
	pingDone := make(chan struct{})
	go c.pingLoop(ctx, conn, pingDone)
	defer close(pingDone)

	// Handle incoming messages. The session's uptime starts here, after any
	// action-runner activation, so a runner Pulse admits but cannot activate
	// keeps backing off.
	sessionStart := time.Now()
	if err := c.handleMessages(ctx, conn); err != nil {
		return &commandSessionEndedError{uptime: time.Since(sessionStart), err: err}
	}
	return nil
}

func (c *CommandClient) webSocketURLOptions() (securityutil.PulseURLValidationOptions, error) {
	if c.actionRunnerOnly {
		if _, err := effectiveActionRunnerInsecureMode(c.pulseURL, c.insecureSkipVerify, c.caCertPath, c.serverFingerprint); err != nil {
			return securityutil.PulseURLValidationOptions{}, err
		}
		return securityutil.PulseURLValidationOptions{}, nil
	}
	if c.proxmoxProxyObserver {
		if !c.proxmoxProxyAllowPlaintext {
			if parsed, err := url.Parse(strings.TrimSpace(c.pulseURL)); err == nil &&
				parsed.Hostname() != "" &&
				(strings.EqualFold(parsed.Scheme, "http") || strings.EqualFold(parsed.Scheme, "ws")) &&
				!securityutil.IsLoopbackHost(parsed.Hostname()) {
				return securityutil.PulseURLValidationOptions{}, errors.New("Pulse URL must use https unless the observer explicitly allows plaintext HTTP")
			}
		}
		return securityutil.PulseURLValidationOptions{
			AllowLocalNetworkHTTP:      false,
			AllowOperatorPlaintextHTTP: c.proxmoxProxyAllowPlaintext,
		}, nil
	}
	return securityutil.PulseURLValidationOptions{AllowLocalNetworkHTTP: true}, nil
}

func (c *CommandClient) buildWebSocketURL() (string, error) {
	options, err := c.webSocketURLOptions()
	if err != nil {
		return "", err
	}
	parsed, err := securityutil.NormalizePulseWebSocketBaseURLWithOptions(c.pulseURL, options)
	if err != nil {
		return "", err
	}

	wsEndpoint := "/api/agent/ws"
	if c.proxmoxProxyOnly {
		wsEndpoint = "/api/agent/proxmox-proxy/ws"
	}
	basePath := strings.TrimRight(parsed.Path, "/")
	if basePath == "" {
		parsed.Path = wsEndpoint
	} else {
		parsed.Path = basePath + wsEndpoint
	}
	parsed.RawPath = ""
	parsed.RawQuery = ""
	parsed.Fragment = ""
	return parsed.String(), nil
}

func (c *CommandClient) buildWebSocketOrigin() (string, error) {
	options, err := c.webSocketURLOptions()
	if err != nil {
		return "", err
	}
	return securityutil.HTTPOriginForWebSocketBaseURLWithOptions(c.pulseURL, options)
}

// prepareGuestStart readies the collector's typed containment. The action
// runner prepares its own before it starts and never comes through here.
func (c *CommandClient) prepareGuestStart(ctx context.Context) {
	if c == nil || c.actionRunnerOnly || c.guestStart == nil {
		return
	}
	if !c.guestStart.hasGuests() && c.packageUpdates == nil {
		return
	}
	c.guestStart.ensure(ctx)
}

// guestStartRegistration is what a collector tells Pulse about starting a
// stopped Proxmox guest: the protocol version when it can, or the closed
// reason it cannot. It says nothing without durable receipts, since Pulse
// refuses every reviewed action then.
func (c *CommandClient) guestStartRegistration() (int, string) {
	if c == nil || c.actionRunnerOnly || c.guestStart == nil || c.operationReceiptVersion() != operationreceipt.ProtocolVersion {
		return 0, ""
	}
	return c.guestStart.registration()
}

// packageUpdateRegistration is what a collector tells Pulse about installing
// this host's package updates, in the same way. It says nothing where the
// machine does not allow APT checks: Pulse already shows that state.
func (c *CommandClient) packageUpdateRegistration() (int, string) {
	if c == nil || c.actionRunnerOnly || c.guestStart == nil || c.packageUpdates == nil || c.operationReceiptVersion() != operationreceipt.ProtocolVersion {
		return 0, ""
	}
	ready, unavailable := c.guestStart.state()
	if ready && c.containerPackages.available() {
		return agentexec.ContainerPackageUpdateProtocolVersion, ""
	}
	if ready {
		return agentexec.HostPackageUpdateProtocolVersion, ""
	}
	return 0, unavailable
}

func (c *CommandClient) containedCapabilities() agentexec.AgentCapabilitiesPayload {
	var report agentexec.AgentCapabilitiesPayload
	report.ProxmoxGuestStartVersion, report.ProxmoxGuestStartUnavailable = c.guestStartRegistration()
	report.HostPackageUpdateVersion, report.HostPackageUpdateUnavailable = c.packageUpdateRegistration()
	return report
}

// msgTypeAgentCapabilities matches agentexec.MsgTypeAgentCapabilities.
const msgTypeAgentCapabilities messageType = "agent_capabilities"

// restateGuestStartIfChanged tells Pulse, on the live session, what this agent
// can now say about starting guests when that differs from what the session
// registered. Containment can become ready, or fail, after a registration
// stopped waiting for it. Nothing is interrupted: the session stays up, and a
// server that predates the message ignores it. Pulse does not acknowledge the
// message and can drop one, so once the answer has changed the current answer
// is sent again on every call for the rest of the session. It is small, and
// the server stores it the same way each time.
func (c *CommandClient) restateGuestStartIfChanged(conn *websocket.Conn) (bool, error) {
	if c == nil || conn == nil || c.actionRunnerOnly || c.guestStart == nil {
		return false, nil
	}
	c.connMu.Lock()
	defer c.connMu.Unlock()
	// A ping loop can outlive its connection by a tick. What it sampled then
	// says nothing about the session that replaced it.
	if c.conn != conn {
		return false, nil
	}
	current := c.containedCapabilities()
	if !c.guestStartRestating && c.guestStartRegistered == current {
		return false, nil
	}
	payload, err := json.Marshal(current)
	if err != nil {
		return false, fmt.Errorf("marshal capabilities payload: %w", err)
	}
	c.guestStartRestating = true
	if err := conn.WriteJSON(wsMessage{Type: msgTypeAgentCapabilities, Timestamp: time.Now(), Payload: payload}); err != nil {
		return false, fmt.Errorf("send capabilities: %w", err)
	}
	return true, nil
}

func (c *CommandClient) sendRegistration(conn *websocket.Conn) error {
	capabilities := c.containedCapabilities()
	c.connMu.Lock()
	c.guestStartRegistered = capabilities
	c.guestStartRestating = false
	c.connMu.Unlock()
	payload, err := json.Marshal(registerPayload{
		AgentID:                  c.agentID,
		Hostname:                 c.hostname,
		Version:                  c.version,
		Platform:                 c.platform,
		Token:                    c.apiToken,
		RuntimeRole:              c.runtimeRole,
		ActionCapability:         c.actionCapability,
		OperationReceiptVersion:  c.operationReceiptVersion(),
		ActionPreflightVersion:   agentexec.ActionPreflightProtocolVersion,
		DockerObservationVersion: agentexec.DockerContainerObservationProtocolVersion,
		GuestExecGuardVersion:    c.guestExecGuardVersion(),

		ProxmoxGuestStartVersion:     capabilities.ProxmoxGuestStartVersion,
		ProxmoxGuestStartUnavailable: capabilities.ProxmoxGuestStartUnavailable,
		HostPackageUpdateVersion:     capabilities.HostPackageUpdateVersion,
		HostPackageUpdateUnavailable: capabilities.HostPackageUpdateUnavailable,
	})
	if err != nil {
		return fmt.Errorf("marshal registration payload: %w", err)
	}

	msg := wsMessage{
		Type:      msgTypeAgentRegister,
		Timestamp: time.Now(),
		Payload:   payload,
	}

	// Every write on a registered session is under connMu. Registration is
	// the first, before any other writer exists, and takes it for the same
	// reason: one rule for the socket.
	c.connMu.Lock()
	defer c.connMu.Unlock()
	return conn.WriteJSON(msg)
}

func (c *CommandClient) guestExecGuardVersion() int {
	if runtime.GOOS == "linux" && !c.actionRunnerOnly {
		return agentexec.GuestExecGuardProtocolVersion
	}
	return 0
}

func (c *CommandClient) operationReceiptVersion() int {
	if c != nil && c.operationReceiptErr == nil && c.operationReceipts != nil {
		return operationreceipt.ProtocolVersion
	}
	return 0
}

func (c *CommandClient) waitForRegistration(conn *websocket.Conn) error {
	if err := conn.SetReadDeadline(time.Now().Add(30 * time.Second)); err != nil {
		return fmt.Errorf("set registration read deadline: %w", err)
	}
	defer func() {
		if err := conn.SetReadDeadline(time.Time{}); err != nil {
			c.logger.Debug().Err(err).Msg("Failed to clear registration read deadline")
		}
	}()

	var msg wsMessage
	if err := conn.ReadJSON(&msg); err != nil {
		return fmt.Errorf("read registration response: %w", err)
	}

	if msg.Type != msgTypeRegistered {
		return fmt.Errorf("unexpected message type: %s", msg.Type)
	}

	var payload registeredPayload
	if err := json.Unmarshal(msg.Payload, &payload); err != nil {
		return fmt.Errorf("parse registration response: %w", err)
	}

	if !payload.Success {
		return fmt.Errorf("registration rejected: %s", payload.Message)
	}

	return nil
}

const (
	commandClientPending int32 = iota
	commandClientAdmitted
	commandClientSuperseded
)

var errCommandClientSuperseded = errors.New("command client was retired under a superseded identity before Pulse admitted it")

// markAdmitted records that Pulse accepted this client's registration. It
// reports false for a client the agent already retired, which must then
// handle nothing.
func (c *CommandClient) markAdmitted() bool {
	if c.admission.CompareAndSwap(commandClientPending, commandClientAdmitted) {
		return true
	}
	return c.admission.Load() == commandClientAdmitted
}

// retireIfNeverAdmitted retires a client Pulse has never admitted, so a later
// registration success cannot let it handle anything. It reports false once
// the client has been admitted.
func (c *CommandClient) retireIfNeverAdmitted() bool {
	return c.admission.CompareAndSwap(commandClientPending, commandClientSuperseded)
}

const defaultCommandPingInterval = 30 * time.Second

// defaultCommandReadTimeout is how long a session may stay silent. Pulse answers
// every keepalive ping, so three missed answers mean the connection is dead even
// when no error arrives, as after a firewall or NAT drops it.
const defaultCommandReadTimeout = 3 * defaultCommandPingInterval

func (c *CommandClient) extendReadDeadline(conn *websocket.Conn) error {
	timeout := c.readTimeout
	if timeout <= 0 {
		timeout = defaultCommandReadTimeout
	}
	return conn.SetReadDeadline(time.Now().Add(timeout))
}

func (c *CommandClient) pingLoop(ctx context.Context, conn *websocket.Conn, done chan struct{}) {
	interval := c.pingInterval
	if interval <= 0 {
		interval = defaultCommandPingInterval
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-done:
			return
		case <-ticker.C:
			c.connMu.Lock()
			if c.conn != nil {
				msg := wsMessage{
					Type:      msgTypeAgentPing,
					Timestamp: time.Now(),
				}
				if err := conn.WriteJSON(msg); err != nil {
					c.logger.Debug().Err(err).Msg("Failed to send ping, closing connection for reconnect")
					_ = conn.Close()
					c.connMu.Unlock()
					return
				}
			}
			c.connMu.Unlock()
			if restated, err := c.restateGuestStartIfChanged(conn); err != nil {
				c.logger.Debug().Err(err).Msg("Failed to tell Pulse that Proxmox guest start readiness changed")
			} else if restated {
				c.logger.Debug().Msg("Told Pulse what this agent can now say about starting Proxmox guests")
			}
		}
	}
}

func computeReconnectDelay(failures int) time.Duration {
	return utils.ExponentialBackoff(reconnectDelay, reconnectMaxDelay, failures, reconnectJitterRatio, reconnectRandFloat64)
}

func (c *CommandClient) launchCancellableRequest(conn *websocket.Conn, requestID, operation string, handle func()) {
	state := c.noteCancellableRequest(conn, requestID)
	if state == nil {
		// The server replays a request id it already dispatched when it wants
		// the durable receipt again, and that replay can arrive on the reader
		// before the previous handler goroutine has released its slot. Wait for
		// that handler instead of dropping the replay, which would leave the
		// server waiting out its full timeout for a result that already exists.
		if inflight := c.inflightCancellableRequest(conn, requestID); inflight != nil {
			go func() {
				<-inflight.done
				c.launchCancellableRequest(conn, requestID, operation, handle)
			}()
			return
		}
		c.logger.Warn().Str("request_id", requestID).Str("operation", operation).Msg("Dropping invalid or over-capacity cancellable request")
		return
	}
	go func() {
		defer c.finishCancellableRequest(conn, requestID, state)
		handle()
	}()
}

// inflightCancellableRequest returns the state currently registered for a
// request id on this connection, or nil when the slot is free or the id is
// invalid.
func (c *CommandClient) inflightCancellableRequest(conn *websocket.Conn, requestID string) *cancellableRequestState {
	requestID = strings.TrimSpace(requestID)
	if requestID == "" || len(requestID) > 128 {
		return nil
	}
	key := cancellableRequestKey{connection: conn, requestID: requestID}
	c.activeCommandsMu.Lock()
	defer c.activeCommandsMu.Unlock()
	return c.cancellableRequests[key]
}

func (c *CommandClient) handleMessages(ctx context.Context, conn *websocket.Conn) error {
	answerPing := conn.PingHandler()
	conn.SetPingHandler(func(data string) error {
		if err := c.extendReadDeadline(conn); err != nil {
			return err
		}
		return answerPing(data)
	})
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}

		if err := c.extendReadDeadline(conn); err != nil {
			return fmt.Errorf("set read deadline: %w", err)
		}
		var msg wsMessage
		if err := conn.ReadJSON(&msg); err != nil {
			return fmt.Errorf("read message: %w", err)
		}
		if c.actionRunnerOnly && !allowedActionRunnerMessage(msg.Type) {
			return fmt.Errorf("action-runner rejected forbidden message type %q", msg.Type)
		}
		if c.proxmoxProxyOnly && msg.Type != msgTypePong && msg.Type != msgTypeProxmoxAPIProxy {
			return fmt.Errorf("proxmox-proxy client rejected forbidden message type %q", msg.Type)
		}

		switch msg.Type {
		case msgTypePong:
			// Ignore pong responses

		case msgTypeExecuteCmd:
			var payload executeCommandPayload
			if err := json.Unmarshal(msg.Payload, &payload); err != nil {
				c.logger.Error().Err(err).Msg("Failed to parse execute_command payload")
				continue
			}

			c.launchCancellableRequest(conn, payload.RequestID, "execute_command", func() {
				c.handleExecuteCommand(ctx, conn, payload)
			})

		case msgTypeReadFile:
			// Handle read_file similarly (uses cat command internally)
			var payload executeCommandPayload
			if err := json.Unmarshal(msg.Payload, &payload); err != nil {
				c.logger.Error().Err(err).Msg("Failed to parse read_file payload")
				continue
			}
			c.launchCancellableRequest(conn, payload.RequestID, "read_file", func() {
				c.handleExecuteCommand(ctx, conn, payload)
			})

		case msgTypeHostUpdate:
			payload, err := agentexec.DecodeHostUpdatePayload(msg.Payload)
			if err != nil {
				c.logger.Error().Err(err).Msg("Failed to parse host_update payload")
				continue
			}
			c.launchCancellableRequest(conn, payload.RequestID, payload.Operation, func() {
				c.handleHostUpdate(ctx, conn, payload)
			})

		case msgTypeProxmoxGuestLifecycle:
			payload, err := agentexec.DecodeProxmoxGuestLifecyclePayload(msg.Payload)
			if err != nil {
				c.logger.Warn().Err(err).Msg("Dropping invalid Proxmox guest lifecycle request")
				continue
			}
			c.launchCancellableRequest(conn, payload.RequestID, payload.Operation, func() {
				c.handleProxmoxGuestLifecycle(ctx, conn, payload)
			})

		case msgTypeActionPreflight:
			payload, err := agentexec.DecodeActionPreflightPayload(msg.Payload)
			if err != nil {
				c.logger.Warn().Err(err).Msg("Dropping invalid action preflight request")
				continue
			}
			go c.handleActionPreflight(ctx, conn, payload)

		case msgTypeDockerContainerObserve:
			payload, err := agentexec.DecodeDockerContainerObservationPayload(msg.Payload)
			if err != nil {
				c.logger.Warn().Err(err).Msg("Dropping invalid docker container observation request")
				continue
			}
			go c.handleDockerContainerObservation(ctx, conn, payload)

		case msgTypeProxmoxAPIProxy:
			payload, err := agentexec.DecodeProxmoxAPIProxyPayload(msg.Payload)
			if err != nil {
				c.logger.Warn().Err(err).Msg("Dropping invalid proxmox API proxy request")
				continue
			}
			go c.handleProxmoxAPIProxy(ctx, conn, payload)

		case msgTypeHostStorageCleanup:
			payload, err := agentexec.DecodeHostStorageCleanupPayload(msg.Payload)
			if err != nil {
				c.logger.Error().Err(err).Msg("Failed to parse host_storage_cleanup payload")
				continue
			}
			c.launchCancellableRequest(conn, payload.RequestID, payload.Operation, func() {
				c.handleHostStorageCleanup(ctx, conn, payload)
			})

		case msgTypeDockerContainerUpdate:
			payload, err := agentexec.DecodeDockerContainerUpdatePayload(msg.Payload)
			if err != nil {
				c.logger.Warn().Err(err).Msg("Dropping invalid docker container update request")
				continue
			}
			c.launchCancellableRequest(conn, payload.RequestID, payload.Operation, func() {
				c.handleDockerContainerUpdate(ctx, conn, payload)
			})

		case msgTypeDockerContainerLifecycle:
			payload, err := agentexec.DecodeDockerContainerLifecyclePayload(msg.Payload)
			if err != nil {
				c.logger.Error().Err(err).Msg("Failed to parse docker container lifecycle payload")
				continue
			}
			c.launchCancellableRequest(conn, payload.RequestID, payload.Operation, func() {
				c.handleDockerContainerLifecycle(ctx, conn, payload)
			})

		case msgTypeOperationQuery:
			query, err := operationreceipt.DecodeQuery(msg.Payload)
			if err != nil {
				c.logger.Warn().Err(err).Msg("Rejected malformed operation receipt query")
				continue
			}
			go c.handleOperationQuery(conn, msg.ID, query)

		case msgTypeDeployPreflight:
			var payload deployPreflightPayload
			if err := json.Unmarshal(msg.Payload, &payload); err != nil {
				c.logger.Error().Err(err).Msg("Failed to parse deploy_preflight payload")
				continue
			}
			go c.handleDeployPreflight(ctx, conn, payload)

		case msgTypeDeployInstall:
			var payload deployInstallPayload
			if err := json.Unmarshal(msg.Payload, &payload); err != nil {
				c.logger.Error().Err(err).Msg("Failed to parse deploy_install payload")
				continue
			}
			go c.handleDeployInstall(ctx, conn, payload)

		case msgTypeDeployCancel:
			var payload deployCancelPayload
			if err := json.Unmarshal(msg.Payload, &payload); err != nil {
				c.logger.Error().Err(err).Msg("Failed to parse deploy_cancel payload")
				continue
			}
			c.handleDeployCancel(payload)

		case msgTypeCancelCmd:
			var payload cancelCommandPayload
			if err := json.Unmarshal(msg.Payload, &payload); err != nil {
				c.logger.Error().Err(err).Msg("Failed to parse cancel_command payload")
				continue
			}
			c.handleCancelCommand(conn, payload)

		default:
			c.logger.Debug().Str("type", string(msg.Type)).Msg("Unknown message type")
		}
	}
}

func (c *CommandClient) handleHostUpdate(ctx context.Context, conn *websocket.Conn, payload agentexec.HostUpdatePayload) {
	identity := agentexec.HostUpdateOperationIdentity(c.agentID, payload)
	updateCtx, cancel, ok := c.beginHostAPTOperation(ctx, conn, identity, payload.RequestID, "Host update", 15*time.Minute, payload.Timeout, c.replayHostUpdate)
	if !ok {
		return
	}
	defer cancel()

	result := agentexec.HostUpdateResultPayload{
		RequestID: strings.TrimSpace(payload.RequestID), ActionID: strings.TrimSpace(payload.ActionID),
		ExecutionPhase: agentexec.HostUpdatePhasePreflight, Verification: agentexec.HostUpdateVerificationInconclusive,
	}
	if updateCtx.Err() != nil {
		result.Error = "host update canceled before mutation dispatch"
	} else if c.packageUpdates == nil {
		result.Error = "host package update service is unavailable"
	} else if payload.ContainerVMID != 0 {
		result = c.containerPackages.apply(updateCtx, payload)
	} else {
		result = c.packageUpdates.Apply(updateCtx, payload)
	}
	completeHostAPTOperation(c, conn, identity, sanitizeHostUpdateReceipt(result), agentexec.HostUpdateReceiptKind, payload.RequestID, "Failed to persist host update terminal receipt", c.sendHostUpdateResult)
}

// actionPreflightTimeout is how long a check may take before the agent refuses.
// APT works out the whole upgrade for one, which takes a small or busy machine far
// longer than looking at a container does.
func actionPreflightTimeout(payload agentexec.ActionPreflightPayload) time.Duration {
	if payload.HostUpdate != nil {
		return agentexec.HostUpdatePreflightTimeout
	}
	return 15 * time.Second
}

func (c *CommandClient) handleActionPreflight(ctx context.Context, conn *websocket.Conn, payload agentexec.ActionPreflightPayload) {
	operation, version, digest := agentexec.ActionPreflightBinding(payload)
	result := agentexec.ActionPreflightResultPayload{
		RequestID: payload.RequestID, ProtocolVersion: payload.ProtocolVersion,
		Operation: operation, OperationVersion: version, RequestDigest: digest,
		CheckedAt: time.Now().UTC(),
	}
	started := time.Now()
	preflightCtx, cancel := context.WithTimeout(ctx, actionPreflightTimeout(payload))
	defer cancel()
	switch {
	case payload.HostUpdate != nil:
		result.Feasible, result.ReasonCode = c.preflightHostUpdate(preflightCtx, *payload.HostUpdate)
	case payload.StorageCleanup != nil:
		result.Feasible, result.ReasonCode = c.preflightStorageCleanup(preflightCtx, *payload.StorageCleanup)
	case payload.DockerLifecycle != nil:
		result.Feasible, result.ReasonCode = c.preflightDockerLifecycle(preflightCtx, *payload.DockerLifecycle)
	case payload.DockerUpdate != nil:
		result.Feasible, result.ReasonCode = c.preflightDockerUpdate(preflightCtx, *payload.DockerUpdate)
	default:
		result.ReasonCode = agentexec.ActionRefusalContractInvalid
	}
	result.CheckedAt = time.Now().UTC()
	if !result.Feasible {
		c.logger.Info().Str("operation", operation).Str("reason_code", result.ReasonCode).
			Dur("took", time.Since(started)).Msg("Refused an action before it started")
	}
	encoded, err := json.Marshal(result)
	if err != nil {
		return
	}
	msg := wsMessage{Type: msgTypeActionPreflightResult, ID: result.RequestID, Timestamp: time.Now(), Payload: encoded}
	c.connMu.Lock()
	err = conn.WriteJSON(msg)
	c.connMu.Unlock()
	if err != nil {
		c.logger.Debug().Err(err).Str("request_id", result.RequestID).Msg("Failed to send action preflight result")
	}
}

func (c *CommandClient) handleDockerContainerObservation(ctx context.Context, conn *websocket.Conn, payload agentexec.DockerContainerObservationPayload) {
	observeCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	observer, ok := c.dockerLifecycle.(interface {
		Observe(context.Context, string, string) (agentexec.DockerContainerObservationSnapshot, error)
	})
	result := agentexec.DockerContainerObservationResultPayload{
		RequestID: payload.RequestID, ActionID: payload.ActionID, ProtocolVersion: payload.ProtocolVersion,
		RequestDigest: payload.RequestDigest,
	}
	if payload.Network {
		if network, supported := c.dockerLifecycle.(DockerNetworkObserver); !supported {
			result.ReasonCode = agentexec.ActionRefusalCapabilityUnavailable
		} else if snapshot, err := network.InspectDockerNetwork(observeCtx, payload.ContainerID); err != nil {
			result.ReasonCode = agentexec.ActionRefusalTargetInspectionUnavailable
		} else {
			result.Observed = true
			result.Snapshot = snapshot
		}
	} else if !ok || observer == nil {
		result.ReasonCode = agentexec.ActionRefusalCapabilityUnavailable
	} else if snapshot, err := observer.Observe(observeCtx, payload.Runtime, payload.ContainerID); err != nil {
		result.ReasonCode = agentexec.ActionRefusalTargetInspectionUnavailable
		c.logger.Debug().Err(err).Str("request_id", payload.RequestID).Msg("Docker container observation failed")
	} else {
		result.Observed = true
		result.Snapshot = snapshot
	}
	encoded, err := json.Marshal(result)
	if err != nil {
		return
	}
	msg := wsMessage{Type: msgTypeDockerContainerObserveResult, ID: result.RequestID, Timestamp: time.Now(), Payload: encoded}
	c.connMu.Lock()
	err = conn.WriteJSON(msg)
	c.connMu.Unlock()
	if err != nil {
		c.logger.Debug().Err(err).Str("request_id", result.RequestID).Msg("Failed to send docker container observation result")
	}
}

func (c *CommandClient) preflightHostUpdate(ctx context.Context, payload agentexec.HostUpdatePayload) (bool, string) {
	if c.packageUpdates == nil {
		return false, agentexec.ActionRefusalCapabilityUnavailable
	}
	if payload.ContainerVMID != 0 {
		return c.containerPackages.preflight(ctx, payload)
	}
	return c.packageUpdates.Preflight(ctx, payload)
}

func (c *CommandClient) preflightStorageCleanup(ctx context.Context, payload agentexec.HostStorageCleanupPayload) (bool, string) {
	if c.storageCleanup == nil {
		return false, agentexec.ActionRefusalCapabilityUnavailable
	}
	return c.storageCleanup.Preflight(ctx, payload)
}

func (c *CommandClient) preflightDockerLifecycle(ctx context.Context, payload agentexec.DockerContainerLifecyclePayload) (bool, string) {
	preflighter, ok := c.dockerLifecycle.(interface {
		Preflight(context.Context, agentexec.DockerContainerLifecyclePayload) (bool, string)
	})
	if !ok || preflighter == nil {
		return false, agentexec.ActionRefusalCapabilityUnavailable
	}
	return preflighter.Preflight(ctx, payload)
}

func (c *CommandClient) preflightDockerUpdate(ctx context.Context, payload agentexec.DockerContainerUpdatePayload) (bool, string) {
	if c.dockerUpdater == nil {
		return false, agentexec.ActionRefusalCapabilityUnavailable
	}
	var err error
	if payload.Network != nil {
		updater, ok := c.dockerUpdater.(NetworkGroupUpdater)
		if !ok {
			return false, agentexec.ActionRefusalCapabilityUnavailable
		}
		release := c.reserveDockerMutation(true)
		if release == nil {
			return false, agentexec.ActionRefusalTargetPreconditionFailed
		}
		defer release()
		err = updater.TypedNetworkUpdatePreflight(ctx, payload)
	} else if payload.Compose != nil {
		updater, ok := c.dockerUpdater.(ComposeServiceUpdater)
		if !ok {
			return false, agentexec.ActionRefusalCapabilityUnavailable
		}
		err = updater.TypedComposeUpdatePreflight(ctx, payload)
	} else {
		err = c.dockerUpdater.TypedContainerUpdatePreflight(ctx, payload.Runtime, payload.ContainerID, payload.ExpectedImageDigest)
	}
	if err != nil {
		return false, agentexec.ActionPreflightReasonCode(err, agentexec.ActionRefusalTargetPreconditionFailed)
	}
	return true, ""
}

// beginHostAPTOperation runs the shared durable admission prefix of the typed
// host APT operation handlers: admit → replay-if-terminal → mark started →
// derive the bounded execution context. ok is false when the handler must
// return without executing.
func (c *CommandClient) beginHostAPTOperation(ctx context.Context, conn *websocket.Conn, identity operationreceipt.Identity, requestID, logLabel string, defaultTimeout time.Duration, payloadTimeout int, replay func(*websocket.Conn, operationreceipt.Record)) (context.Context, context.CancelFunc, bool) {
	record, admitted, err := c.admitOperation(identity)
	if err != nil {
		c.logger.Warn().Err(err).Str("request_id", requestID).Msg(logLabel + " durable admission refused")
		return nil, nil, false
	}
	if !admitted {
		if record.State == operationreceipt.StateTerminal {
			replay(conn, record)
		}
		return nil, nil, false
	}
	if _, err := c.operationReceipts.MarkStarted(identity); err != nil {
		c.logger.Warn().Err(err).Str("request_id", requestID).Msg(logLabel + " durable start refused")
		return nil, nil, false
	}
	timeout := time.Duration(payloadTimeout) * time.Second
	if timeout <= 0 {
		timeout = defaultTimeout
	}
	opCtx, cancel := context.WithTimeout(ctx, timeout)
	state, _ := c.registerActiveCommand(conn, requestID, cancel)
	return opCtx, func() {
		c.finishCancellableRequest(conn, requestID, state)
		cancel()
	}, true
}

// completeHostAPTOperation persists the sanitized terminal receipt and sends
// the result over the live connection, sharing the terminal suffix of the
// typed host APT operation handlers.
func completeHostAPTOperation[Res any](c *CommandClient, conn *websocket.Conn, identity operationreceipt.Identity, result Res, receiptKind string, requestID, persistFailureMsg string, send func(*websocket.Conn, Res)) {
	encoded, err := json.Marshal(result)
	if err != nil {
		return
	}
	if _, err := c.operationReceipts.Complete(identity, operationreceipt.TerminalEnvelope{Kind: receiptKind, Version: agentexec.HostAPTReceiptVersion, Payload: encoded}); err != nil {
		c.logger.Error().Err(err).Str("request_id", requestID).Msg(persistFailureMsg)
		return
	}
	send(conn, result)
}

func (c *CommandClient) sendHostUpdateResult(conn *websocket.Conn, result agentexec.HostUpdateResultPayload) {
	encoded, err := json.Marshal(result)
	if err != nil {
		c.logger.Error().Err(err).Str("request_id", result.RequestID).Msg("Failed to marshal host update result")
		return
	}
	msg := wsMessage{
		Type:      msgTypeHostUpdateResult,
		ID:        result.RequestID,
		Timestamp: time.Now(),
		Payload:   encoded,
	}
	c.connMu.Lock()
	err = conn.WriteJSON(msg)
	c.connMu.Unlock()
	if err != nil {
		c.logger.Error().Err(err).Str("request_id", result.RequestID).Msg("Failed to send host update result")
	}
}

func (c *CommandClient) handleHostStorageCleanup(ctx context.Context, conn *websocket.Conn, payload agentexec.HostStorageCleanupPayload) {
	identity := agentexec.HostStorageCleanupOperationIdentity(c.agentID, payload)
	cleanupCtx, cancel, ok := c.beginHostAPTOperation(ctx, conn, identity, payload.RequestID, "Host cleanup", 5*time.Minute, payload.Timeout, c.replayHostStorageCleanup)
	if !ok {
		return
	}
	defer cancel()

	result := agentexec.HostStorageCleanupResultPayload{
		RequestID: strings.TrimSpace(payload.RequestID), ActionID: strings.TrimSpace(payload.ActionID),
		ExecutionPhase: agentexec.HostStorageCleanupPhasePreflight, Verification: agentexec.HostStorageCleanupVerificationInconclusive,
	}
	if cleanupCtx.Err() != nil {
		result.Error = "host cleanup canceled before mutation dispatch"
	} else if c.storageCleanup == nil {
		result.Error = "host storage cleanup service is unavailable"
	} else {
		result = c.storageCleanup.Apply(cleanupCtx, payload)
	}
	completeHostAPTOperation(c, conn, identity, sanitizeHostStorageCleanupReceipt(result), agentexec.HostStorageCleanupReceiptKind, payload.RequestID, "Failed to persist host cleanup terminal receipt", c.sendHostStorageCleanupResult)
}

func (c *CommandClient) handleDockerContainerLifecycle(ctx context.Context, conn *websocket.Conn, payload agentexec.DockerContainerLifecyclePayload) {
	identity := agentexec.DockerContainerLifecycleOperationIdentity(c.agentID, payload)
	record, admitted, err := c.admitOperation(identity)
	if err != nil {
		c.logger.Warn().Err(err).Str("request_id", payload.RequestID).Msg("Docker lifecycle durable admission refused")
		return
	}
	if !admitted {
		if record.State == operationreceipt.StateTerminal {
			c.replayDockerContainerLifecycle(conn, record)
		}
		return
	}
	if _, err := c.operationReceipts.MarkStarted(identity); err != nil {
		c.logger.Warn().Err(err).Str("request_id", payload.RequestID).Msg("Docker lifecycle durable start refused")
		return
	}
	timeout := time.Duration(payload.Timeout) * time.Second
	if timeout <= 0 {
		timeout = 2 * time.Minute
	}
	operationCtx, cancel := context.WithTimeout(ctx, timeout)
	state, _ := c.registerActiveCommand(conn, payload.RequestID, cancel)
	defer c.finishCancellableRequest(conn, payload.RequestID, state)
	defer cancel()
	result := agentexec.DockerContainerLifecycleResultPayload{
		RequestID: payload.RequestID, ActionID: payload.ActionID, Operation: payload.Operation,
		OperationVersion: payload.OperationVersion, RequestDigest: payload.RequestDigest, ContainerID: payload.ContainerID,
		ExecutionPhase: agentexec.DockerContainerPhasePreflight,
	}
	if operationCtx.Err() != nil {
		result.Error = "container lifecycle canceled before mutation dispatch"
	} else if c.dockerLifecycle == nil {
		result.Error = "typed container lifecycle service is unavailable"
	} else {
		if release := c.reserveDockerMutation(false); release != nil {
			defer release()
			result = c.dockerLifecycle.Apply(operationCtx, payload)
		} else {
			result.Error = "Docker maintenance is active or awaiting recovery"
		}
	}
	result.Error = sanitizeDockerLifecycleError(result.Error)
	encoded, err := json.Marshal(result)
	if err != nil {
		return
	}
	if _, err := c.operationReceipts.Complete(identity, operationreceipt.TerminalEnvelope{Kind: agentexec.DockerContainerLifecycleReceiptKind, Version: agentexec.DockerContainerLifecycleReceiptVersion, Payload: encoded}); err != nil {
		c.logger.Error().Err(err).Str("request_id", payload.RequestID).Msg("Failed to persist docker lifecycle terminal receipt")
		return
	}
	c.sendDockerContainerLifecycleResult(conn, result)
}

func (c *CommandClient) sendDockerContainerLifecycleResult(conn *websocket.Conn, result agentexec.DockerContainerLifecycleResultPayload) {
	encoded, err := json.Marshal(result)
	if err != nil {
		return
	}
	msg := wsMessage{Type: msgTypeDockerContainerLifecycleResult, ID: result.RequestID, Timestamp: time.Now(), Payload: encoded}
	c.connMu.Lock()
	err = conn.WriteJSON(msg)
	c.connMu.Unlock()
	if err != nil {
		c.logger.Error().Err(err).Str("request_id", result.RequestID).Msg("Failed to send docker lifecycle result")
	}
}

func (c *CommandClient) admitOperation(identity operationreceipt.Identity) (operationreceipt.Record, bool, error) {
	if c.operationReceiptErr != nil {
		return operationreceipt.Record{}, false, c.operationReceiptErr
	}
	if c.operationReceipts == nil {
		return operationreceipt.Record{}, false, fmt.Errorf("operation receipt store unavailable")
	}
	return c.operationReceipts.Admit(identity)
}

func (c *CommandClient) handleOperationQuery(conn *websocket.Conn, correlationID string, query operationreceipt.Query) {
	var result operationreceipt.QueryResult
	var err error
	if query.Identity.AgentID != c.agentID {
		err = operationreceipt.ErrBindingConflict
	} else if c.operationReceiptErr != nil {
		err = c.operationReceiptErr
	} else if c.operationReceipts == nil {
		err = fmt.Errorf("operation receipt store unavailable")
	} else {
		result, err = c.operationReceipts.Query(query.Identity)
	}
	if err != nil {
		c.logger.Warn().Err(err).Str("request_id", query.Identity.AttemptID).Msg("Operation receipt query refused")
		return
	}
	encoded, err := json.Marshal(result)
	if err != nil {
		return
	}
	msg := wsMessage{Type: msgTypeOperationQueryResult, ID: strings.TrimSpace(correlationID), Timestamp: time.Now(), Payload: encoded}
	c.connMu.Lock()
	err = conn.WriteJSON(msg)
	c.connMu.Unlock()
	if err != nil {
		c.logger.Debug().Err(err).Str("request_id", query.Identity.AttemptID).Msg("Failed to send operation receipt query result")
	}
}

func (c *CommandClient) replayHostUpdate(conn *websocket.Conn, record operationreceipt.Record) {
	var result agentexec.HostUpdateResultPayload
	if err := json.Unmarshal(record.Result, &result); err == nil {
		c.sendHostUpdateResult(conn, result)
	}
}

func (c *CommandClient) replayHostStorageCleanup(conn *websocket.Conn, record operationreceipt.Record) {
	var result agentexec.HostStorageCleanupResultPayload
	if err := json.Unmarshal(record.Result, &result); err == nil {
		c.sendHostStorageCleanupResult(conn, result)
	}
}

func (c *CommandClient) replayDockerContainerLifecycle(conn *websocket.Conn, record operationreceipt.Record) {
	var result agentexec.DockerContainerLifecycleResultPayload
	if err := json.Unmarshal(record.Result, &result); err == nil {
		c.sendDockerContainerLifecycleResult(conn, result)
	}
}

func sanitizeDockerLifecycleError(value string) string {
	switch strings.TrimSpace(value) {
	case "":
		return ""
	case "container lifecycle mutation acknowledgement timed out",
		"container lifecycle mutation acknowledgement canceled",
		"container lifecycle mutation acknowledgement unavailable",
		"container did not stay up",
		agentexec.DockerContainerKeepsRestartingError:
		// Fixed messages retain the cause without daemon output or endpoints.
		return strings.TrimSpace(value)
	}
	return "typed container lifecycle did not complete as requested"
}

func sanitizeHostUpdateReceipt(result agentexec.HostUpdateResultPayload) agentexec.HostUpdateResultPayload {
	result.Before.Packages, result.After.Packages = nil, nil
	result.Before.Error, result.After.Error = "", ""
	// The regular report carries these. An older agent or server doesn't know
	// them, and refuses its whole receipt store or the result over one.
	for _, snapshot := range []*agentexec.HostPackageUpdateSnapshot{&result.Before, &result.After} {
		snapshot.StaleLists, snapshot.NeedsRepair = false, false
		snapshot.OSName, snapshot.OSVersion = "", ""
	}
	if result.Error != "" {
		result.Error = "typed host update did not complete"
	}
	return result
}

func sanitizeHostStorageCleanupReceipt(result agentexec.HostStorageCleanupResultPayload) agentexec.HostStorageCleanupResultPayload {
	result.Before.Error, result.After.Error = "", ""
	if result.Error != "" {
		result.Error = "typed host cleanup did not complete"
	}
	return result
}

func hostOperationReceiptConfig() operationreceipt.Config {
	return operationreceipt.Config{Validators: map[string]map[int]operationreceipt.TerminalValidator{
		agentexec.HostUpdateReceiptKind: {agentexec.HostAPTReceiptVersion: func(identity operationreceipt.Identity, payload json.RawMessage) error {
			result, err := agentexec.DecodeHostUpdateResultPayload(payload)
			if err != nil {
				return err
			}
			if len(result.Before.Packages) > 0 || len(result.After.Packages) > 0 || result.Before.Error != "" || result.After.Error != "" {
				return fmt.Errorf("host update receipt contains non-persistable detail")
			}
			return agentexec.ValidateHostUpdateReceiptForIdentity(identity, result)
		}},
		agentexec.HostStorageCleanupReceiptKind: {agentexec.HostAPTReceiptVersion: func(identity operationreceipt.Identity, payload json.RawMessage) error {
			result, err := agentexec.DecodeHostStorageCleanupResultPayload(payload)
			if err != nil {
				return err
			}
			if result.Before.Error != "" || result.After.Error != "" {
				return fmt.Errorf("host cleanup receipt contains non-persistable detail")
			}
			return agentexec.ValidateHostStorageCleanupReceiptForIdentity(identity, result)
		}},
		agentexec.DockerContainerLifecycleReceiptKind: {agentexec.DockerContainerLifecycleReceiptVersion: func(identity operationreceipt.Identity, payload json.RawMessage) error {
			result, err := agentexec.DecodeDockerContainerLifecycleResultPayload(payload)
			if err != nil {
				return err
			}
			if result.RequestID != identity.AttemptID || result.ActionID != identity.ActionID || result.Operation != identity.OperationKind || result.OperationVersion != identity.OperationVersion || result.RequestDigest != identity.RequestDigest {
				return operationreceipt.ErrBindingConflict
			}
			return nil
		}},
		agentexec.DockerContainerUpdateReceiptKind: {agentexec.DockerContainerUpdateReceiptVersion: func(identity operationreceipt.Identity, payload json.RawMessage) error {
			result, err := agentexec.DecodeDockerContainerUpdateResultPayload(payload)
			if err != nil {
				return err
			}
			if result.RequestID != identity.AttemptID || result.ActionID != identity.ActionID || result.Operation != identity.OperationKind || result.OperationVersion != identity.OperationVersion || result.RequestDigest != identity.RequestDigest {
				return operationreceipt.ErrBindingConflict
			}
			return nil
		}},
		agentexec.ProxmoxGuestLifecycleReceiptKind: {agentexec.ProxmoxGuestLifecycleReceiptVersion: func(identity operationreceipt.Identity, payload json.RawMessage) error {
			result, err := agentexec.DecodeProxmoxGuestLifecycleResultPayload(payload)
			if err != nil {
				return err
			}
			if result.RequestID != identity.AttemptID || result.ActionID != identity.ActionID || result.Operation != identity.OperationKind || result.OperationVersion != identity.OperationVersion || result.RequestDigest != identity.RequestDigest {
				return operationreceipt.ErrBindingConflict
			}
			return nil
		}},
	}}
}

func (c *CommandClient) sendHostStorageCleanupResult(conn *websocket.Conn, result agentexec.HostStorageCleanupResultPayload) {
	encoded, err := json.Marshal(result)
	if err != nil {
		c.logger.Error().Err(err).Str("request_id", result.RequestID).Msg("Failed to marshal host storage cleanup result")
		return
	}
	msg := wsMessage{
		Type:      msgTypeHostStorageCleanupResult,
		ID:        result.RequestID,
		Timestamp: time.Now(),
		Payload:   encoded,
	}
	c.connMu.Lock()
	err = conn.WriteJSON(msg)
	c.connMu.Unlock()
	if err != nil {
		c.logger.Error().Err(err).Str("request_id", result.RequestID).Msg("Failed to send host storage cleanup result")
	}
}

func (c *CommandClient) handleExecuteCommand(ctx context.Context, conn *websocket.Conn, payload executeCommandPayload) {
	startTime := time.Now()

	c.logger.Info().
		Str("request_id", payload.RequestID).
		Str("command_hash", agentexec.ComputeCommandApprovalHash(payload.Command, normalizedCommandTargetType(payload.TargetType), payload.TargetID)).
		Str("approval_id", payload.ApprovalID).
		Str("target_type", payload.TargetType).
		Str("target_id", payload.TargetID).
		Msg("Executing command")

	cmdCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	state, _ := c.registerActiveCommand(conn, payload.RequestID, cancel)
	defer c.finishCancellableRequest(conn, payload.RequestID, state)

	result := c.executeCommand(cmdCtx, payload)
	result.Duration = time.Since(startTime).Milliseconds()
	limitCommandResultOutput(&result, maxEncodedCommandOutput)

	// Send result back
	resultPayload, err := json.Marshal(result)
	if err != nil {
		c.logger.Error().Err(err).Str("request_id", payload.RequestID).Msg("Failed to marshal command result")
		return
	}
	msg := wsMessage{
		Type:      msgTypeCommandResult,
		ID:        payload.RequestID,
		Timestamp: time.Now(),
		Payload:   resultPayload,
	}

	c.connMu.Lock()
	writeErr := conn.WriteJSON(msg)
	c.connMu.Unlock()

	if writeErr != nil {
		c.logger.Error().Err(writeErr).Str("request_id", payload.RequestID).Msg("Failed to send command result")
	} else {
		c.logger.Info().
			Str("request_id", payload.RequestID).
			Bool("success", result.Success).
			Int("exit_code", result.ExitCode).
			Int64("duration_ms", result.Duration).
			Msg("Command completed")
	}
}

// limitCommandResultOutput cuts stdout and stderr so that together they take at
// most limit bytes once JSON-encoded. The cap on the output itself is not
// enough: there are two streams, and quotes, line breaks, markup and bytes that
// are not text take two to six bytes each in JSON.
func limitCommandResultOutput(result *commandResultPayload, limit int) {
	// Errors are usually short, so stderr keeps a quarter and stdout the rest.
	stderrSize, _ := jsonTextPrefix(result.Stderr, limit)
	stdoutSize, stdoutEnd := jsonTextPrefix(result.Stdout, limit-min(stderrSize, limit/4))
	_, stderrEnd := jsonTextPrefix(result.Stderr, limit-stdoutSize)
	if stdoutEnd < len(result.Stdout) {
		result.Stdout = result.Stdout[:stdoutEnd] + outputTruncatedMsg
	}
	if stderrEnd < len(result.Stderr) {
		result.Stderr = result.Stderr[:stderrEnd] + outputTruncatedMsg
	}
}

// jsonTextPrefix returns how much of text fits in limit bytes of JSON: the size
// it takes there and where it ends in text. It never splits a character.
func jsonTextPrefix(text string, limit int) (size, end int) {
	for end < len(text) {
		r, width := utf8.DecodeRuneInString(text[end:])
		cost := width
		switch {
		case r == '"' || r == '\\' || r == '\n' || r == '\r' || r == '\t':
			cost = 2
		case r < ' ' || r == '<' || r == '>' || r == '&' || r == '\u2028' || r == '\u2029' || (r == utf8.RuneError && width == 1):
			cost = 6
		}
		if size+cost > limit {
			break
		}
		size += cost
		end += width
	}
	return size, end
}

func (c *CommandClient) noteCancellableRequest(conn *websocket.Conn, requestID string) *cancellableRequestState {
	requestID = strings.TrimSpace(requestID)
	if requestID == "" || len(requestID) > 128 {
		return nil
	}
	key := cancellableRequestKey{connection: conn, requestID: requestID}
	c.activeCommandsMu.Lock()
	defer c.activeCommandsMu.Unlock()
	if c.cancellableRequests == nil {
		c.cancellableRequests = make(map[cancellableRequestKey]*cancellableRequestState)
	}
	if _, exists := c.cancellableRequests[key]; exists || len(c.cancellableRequests) >= maxCancellableRequestsPerConnection {
		return nil
	}
	state := newCancellableRequestState()
	c.cancellableRequests[key] = state
	return state
}

// registerActiveCommand atomically consumes a cancellation that arrived after
// the WebSocket reader admitted the request but before its handler goroutine
// registered. false means the handler must not cross provider handoff.
func (c *CommandClient) registerActiveCommand(conn *websocket.Conn, requestID string, cancel context.CancelFunc) (*cancellableRequestState, bool) {
	key := cancellableRequestKey{connection: conn, requestID: strings.TrimSpace(requestID)}
	c.activeCommandsMu.Lock()
	if c.cancellableRequests == nil {
		c.cancellableRequests = make(map[cancellableRequestKey]*cancellableRequestState)
	}
	state, exists := c.cancellableRequests[key]
	if !exists {
		if len(c.cancellableRequests) >= maxCancellableRequestsPerConnection {
			c.activeCommandsMu.Unlock()
			cancel()
			return nil, false
		}
		state = newCancellableRequestState()
		c.cancellableRequests[key] = state
	}
	if state.cancel != nil {
		c.activeCommandsMu.Unlock()
		cancel()
		return nil, false
	}
	state.cancel = cancel
	canceled := state.canceled
	c.activeCommandsMu.Unlock()
	if canceled {
		cancel()
		return state, false
	}
	return state, true
}

func (c *CommandClient) finishCancellableRequest(conn *websocket.Conn, requestID string, state *cancellableRequestState) {
	key := cancellableRequestKey{connection: conn, requestID: strings.TrimSpace(requestID)}
	c.activeCommandsMu.Lock()
	released := false
	if current := c.cancellableRequests[key]; state != nil && current == state {
		delete(c.cancellableRequests, key)
		released = true
	}
	c.activeCommandsMu.Unlock()
	if released && state.done != nil {
		close(state.done)
	}
}

func (c *CommandClient) clearCancellableRequests(conn *websocket.Conn) {
	var cancels []context.CancelFunc
	c.activeCommandsMu.Lock()
	for key, state := range c.cancellableRequests {
		if key.connection != conn {
			continue
		}
		// Retain the canceled state until the already-launched handler consumes
		// it or its wrapper exits. Deleting a not-yet-registered entry here would
		// let that handler recreate the key after disconnect and cross provider
		// handoff under a dead WebSocket generation.
		state.canceled = true
		if state != nil && state.cancel != nil {
			cancels = append(cancels, state.cancel)
		}
	}
	c.activeCommandsMu.Unlock()
	for _, cancel := range cancels {
		cancel()
	}
}

// handleCancelCommand aborts an in-flight command or durable typed-operation
// context the server has stopped waiting for. Generic commands reap their
// process group; typed mutations persist an indeterminate terminal receipt
// when cancellation arrives after provider handoff.
func (c *CommandClient) handleCancelCommand(conn *websocket.Conn, payload cancelCommandPayload) {
	key := cancellableRequestKey{connection: conn, requestID: strings.TrimSpace(payload.RequestID)}
	c.activeCommandsMu.Lock()
	state, ok := c.cancellableRequests[key]
	var cancel context.CancelFunc
	if ok && state != nil {
		if state.cancel == nil {
			state.canceled = true
		} else {
			cancel = state.cancel
		}
	}
	c.activeCommandsMu.Unlock()

	if cancel != nil {
		c.logger.Info().Str("request_id", payload.RequestID).Msg("Canceling command at server request")
		cancel()
	} else if ok {
		c.logger.Info().Str("request_id", payload.RequestID).Msg("Remembering cancellation until request handler registers")
	} else {
		// Common benign race: the result was already sent while the cancellation
		// was in flight. Unknown request IDs are never retained for future work.
		c.logger.Debug().Str("request_id", payload.RequestID).Msg("No active command to cancel")
	}
}

func wrapCommand(payload executeCommandPayload) string {
	targetType := strings.ToLower(strings.TrimSpace(payload.TargetType))
	targetID := strings.TrimSpace(payload.TargetID)

	// Only validate TargetID when it will be interpolated into the command
	// (container and vm types). Host type doesn't use TargetID in the command.
	needsTargetID := targetType == "container" || targetType == "vm"

	if needsTargetID {
		if targetID == "" {
			return "sh -c 'echo \"Error: missing target ID\" >&2; exit 1'"
		}
		// Validate TargetID to prevent shell injection - defense in depth
		if !safeTargetIDPattern.MatchString(targetID) {
			// Return a command that fails with non-zero exit and error message
			return "sh -c 'echo \"Error: invalid target ID\" >&2; exit 1'"
		}

		// Wrap command in sh -c so shell metacharacters (pipes, redirects, globs)
		// are processed inside the container/VM, not on the Proxmox host.
		// Without this, "pct exec 141 -- grep pattern /var/log/*.log" would
		// expand the glob on the host (where /var/log/*.log doesn't exist).
		quotedCmd := shellQuote(payload.Command)

		if targetType == "container" {
			return fmt.Sprintf("pct exec %s -- sh -c %s", targetID, quotedCmd)
		}
		if targetType == "vm" {
			return fmt.Sprintf("qm guest exec %s -- sh -c %s", targetID, quotedCmd)
		}
	}

	return payload.Command
}

// shellQuote safely quotes a string for use as a shell argument.
// Uses single quotes and escapes any embedded single quotes.
func shellQuote(s string) string {
	escaped := strings.ReplaceAll(s, "'", "'\"'\"'")
	return "'" + escaped + "'"
}

func (c *CommandClient) currentCommandPolicy() *agentexec.CommandPolicy {
	if c != nil && c.commandPolicy != nil {
		return c.commandPolicy
	}
	return agentexec.DefaultPolicy()
}

func (c *CommandClient) authorizeCommand(payload executeCommandPayload) error {
	switch c.currentCommandPolicy().EvaluateForTarget(payload.Command, payload.TargetType) {
	case agentexec.PolicyBlock:
		return fmt.Errorf("command blocked by policy")
	case agentexec.PolicyRequireApproval:
		// Trusted commands come from vetted Pulse-internal subsystems over an
		// authenticated WebSocket; they do not require user approval. The
		// PolicyBlock branch above still enforces hard limits.
		if payload.Trusted {
			return nil
		}
		if strings.TrimSpace(payload.ApprovalID) == "" {
			return fmt.Errorf("command requires approval")
		}
		if err := agentexec.VerifyCommandApprovalGrant(c.apiToken, c.agentID, payload.toAgentExecPayload(), time.Now()); err != nil {
			commandApprovalGrantRejectionsTotal.WithLabelValues(agentexec.ApprovalGrantVerificationReason(err)).Inc()
			return fmt.Errorf("command approval grant invalid: %w", err)
		}
	}
	return nil
}

func (p executeCommandPayload) toAgentExecPayload() agentexec.ExecuteCommandPayload {
	return agentexec.ExecuteCommandPayload{
		RequestID:     strings.TrimSpace(p.RequestID),
		Command:       p.Command,
		ApprovalID:    strings.TrimSpace(p.ApprovalID),
		ApprovalGrant: p.ApprovalGrant,
		TargetType:    normalizedCommandTargetType(p.TargetType),
		TargetID:      strings.TrimSpace(p.TargetID),
		Timeout:       p.Timeout,
		Trusted:       p.Trusted,
	}
}

func normalizedCommandTargetType(targetType string) string {
	normalized := strings.ToLower(strings.TrimSpace(targetType))
	if normalized == "" || normalized == "host" {
		return "agent"
	}
	return normalized
}

func (c *CommandClient) ensureSSHKnownHostsManager() (sshknownhosts.Manager, error) {
	if c == nil {
		return nil, fmt.Errorf("command client is nil")
	}

	c.sshKnownHostsOnce.Do(func() {
		if c.sshKnownHosts != nil {
			return
		}

		stateDir := strings.TrimSpace(c.stateDir)
		if stateDir == "" {
			stateDir = defaultStateDir
		}

		c.sshKnownHosts, c.sshKnownHostsErr = sshknownhosts.NewManager(filepath.Join(stateDir, "ssh_known_hosts"))
	})

	if c.sshKnownHostsErr != nil {
		return nil, c.sshKnownHostsErr
	}
	if c.sshKnownHosts == nil {
		return nil, fmt.Errorf("ssh known_hosts manager is not configured")
	}
	return c.sshKnownHosts, nil
}

func (c *CommandClient) executeCommand(ctx context.Context, payload executeCommandPayload) commandResultPayload {
	result := commandResultPayload{
		RequestID: payload.RequestID,
	}

	if err := c.authorizeCommand(payload); err != nil {
		result.Error = err.Error()
		result.ExitCode = -1
		result.Success = false
		return result
	}

	// Determine timeout
	timeout := time.Duration(payload.Timeout) * time.Second
	if timeout <= 0 {
		timeout = 60 * time.Second
	}

	cmdCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var guard *guestExecGuard
	var vmid string
	uncertain := false
	if strings.EqualFold(strings.TrimSpace(payload.TargetType), "vm") {
		var valid bool
		vmid, valid = canonicalGuestExecVMID(payload.TargetID)
		if !valid {
			result.Error = agentexec.GuestExecDeferred(agentexec.GuestExecInvalidTarget).Error()
			result.ExitCode = -1
			return result
		}
		guard = c.guestExecAdmission
		if guard == nil {
			guard = localGuestExecGuard
		}
		release, err := guard.acquire(cmdCtx, vmid)
		if err != nil {
			result.Error = err.Error()
			if !agentexec.IsGuestExecDeferred(result.Error) {
				result.Error = agentexec.GuestExecDeferred("the command was canceled before guest admission").Error()
			}
			result.ExitCode = -1
			return result
		}
		defer func() { release(uncertain) }()
		if err := guard.verifyUnlocked(cmdCtx, vmid); err != nil {
			result.Error = err.Error()
			result.ExitCode = -1
			return result
		}
	}

	command := wrapCommand(payload)

	// The policy approves a log read by path name, and a name under /var/log
	// can be a symbolic link to any file. For a read on this host the agent
	// opens the files beneath /var/log itself and the program gets those
	// descriptors. Inside a guest the names resolve in the guest.
	var logRead *confinedLogRead
	if guard == nil && command == payload.Command && runtime.GOOS != "windows" {
		if read, ok := c.currentCommandPolicy().AutoApprovedLogRead(payload.Command); ok {
			var err error
			if logRead, err = confineLogRead(read); err != nil {
				result.Error = err.Error()
				result.ExitCode = -1
				return result
			}
			defer logRead.Close()
			if len(logRead.files) == 0 {
				// Without a file operand the program would read standard
				// input or the current directory instead.
				result.ExitCode = 1
				logRead.finish(&result)
				return result
			}
			command = logRead.command
		}
	}

	// Execute the command
	var cmd *exec.Cmd
	if guard != nil {
		// No host-shell or PATH interpretation of the owning VM/CLI. The
		// guest shell still receives the original, policy-approved command.
		args := []string{"guest", "exec", vmid}
		if payload.Timeout > qmGuestExecDefaultTimeoutSeconds {
			args = append(args, "--timeout", strconv.Itoa(payload.Timeout))
		}
		args = append(args, "--", "sh", "-c", payload.Command)
		cmd = execCommandContext(cmdCtx, localGuestExecQM, args...)
	} else if runtime.GOOS == "windows" {
		cmd = execCommandContext(cmdCtx, "cmd", "/C", command)
	} else {
		cmd = execCommandContext(cmdCtx, "sh", "-c", command)
	}
	// Commands get the host's runtime environment, not the agent's own
	// configuration; unapproved reads also lose credential-named variables
	// and the variables that change how sh or grep read the command.
	approvedOrTrusted := payload.Trusted || strings.TrimSpace(payload.ApprovalID) != ""
	cmd.Env = commandEnvironment(os.Environ(), runtime.GOOS, approvedOrTrusted)

	// Kill the whole process tree on timeout or cancellation, not just the
	// direct shell. Server-issued commands routinely spawn grandchildren
	// (pct exec → lxc-attach → docker); killing only the shell orphans those
	// and, when the target is wedged, accumulates hung processes on the host
	// every poll cycle until the machine runs out of PIDs (delly incident
	// 2026-07-07, minipc incident 2026-08-20).
	configureCommandProcessGroup(cmd)
	// Bound Wait even if an orphaned grandchild inherits our stdout/stderr
	// pipes and keeps them open past process exit.
	cmd.WaitDelay = commandWaitDelay

	stdout := newCappedBuffer(maxCommandOutputSize)
	stderr := newCappedBuffer(maxCommandOutputSize)
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	if logRead != nil {
		cmd.ExtraFiles = logRead.files
	}

	err := cmd.Run()
	outputIncomplete := errors.Is(err, exec.ErrWaitDelay)

	result.Stdout = stdout.String()
	result.Stderr = stderr.String()

	if errors.Is(err, exec.ErrWaitDelay) {
		// The command itself exited successfully; only the inherited pipes
		// were still open (e.g. a deliberately backgrounded child).
		err = nil
	}

	if err != nil {
		if cmdCtx.Err() == context.DeadlineExceeded {
			result.Error = "command timed out"
			result.ExitCode = -1
			result.Success = false
		} else if cmdCtx.Err() == context.Canceled {
			// The server told us it stopped waiting for this request.
			result.Error = "command canceled"
			result.ExitCode = -1
			result.Success = false
		} else if exitErr, ok := err.(*exec.ExitError); ok {
			result.ExitCode = exitErr.ExitCode()
			result.Success = false
		} else {
			result.Error = err.Error()
			result.ExitCode = -1
			result.Success = false
		}
	} else {
		result.ExitCode = 0
		result.Success = true
	}
	if logRead != nil {
		logRead.finish(&result)
	}

	if guard != nil {
		guest, terminal := decodeGuestExecOutcome(result.Stdout)
		// Killing the local qm process does not prove a handed-off guest
		// command stopped. Never retry it or immediately start the next one.
		if err != nil || cmdCtx.Err() != nil || outputIncomplete || !terminal {
			uncertain = true
			result.Success = false
			result.Error = agentexec.GuestExecDeferred(agentexec.GuestExecCompletionUnknown).Error()
		} else if err := guard.verifyUnlocked(cmdCtx, vmid); err != nil {
			uncertain = true
			result.Success = false
			result.Error = err.Error()
		} else {
			// For verified completion, the command payload describes the
			// guest, not qm's successful delivery of a failing command.
			// Wrapper stderr remains diagnostic output, never evidence.
			if result.Stderr != "" && guest.stderr != "" {
				guest.stderr += "\n" + result.Stderr
			} else if result.Stderr != "" {
				guest.stderr = result.Stderr
			}
			result.Stdout, result.Stderr = guest.stdout, guest.stderr
			result.ExitCode, result.Error = guest.exitCode, guest.error
			result.Success = guest.error == ""
		}
		// Unverified completion/postflight retains the actual CLI exit/output.
		// Discovery must not treat that raw diagnostic as fresh evidence.
	}

	return result
}

// Close closes the command client connection
func (c *CommandClient) Close() error {
	c.connMu.Lock()
	defer c.connMu.Unlock()

	if c.done == nil {
		c.done = make(chan struct{})
	}
	select {
	case <-c.done:
	default:
		close(c.done)
	}

	var closeErr error
	if c.conn != nil {
		closeErr = c.conn.Close()
		c.conn = nil
	}
	c.operationReceiptCloseOnce.Do(func() {
		if c.operationReceipts != nil {
			c.operationReceiptCloseErr = c.operationReceipts.Close()
		}
	})
	if closeErr != nil {
		return closeErr
	}
	return c.operationReceiptCloseErr
}
