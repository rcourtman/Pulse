package chat

import (
	"fmt"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/ai/tools"
)

// getSystemPrompt builds the full system prompt including the current mode context.
// This is called at request time so the prompt reflects the current mode and the
// current wall-clock time. The base prompt is frozen when the loop is created at
// service start, so anything that must stay fresh per turn (mode, current time)
// is appended here rather than baked into baseSystemPrompt.
func (a *AgenticLoop) getSystemPrompt() string {
	_, prompt := a.systemPromptParts()
	return prompt
}

// systemPromptParts returns the full system prompt together with its stable
// leading prefix. The prefix (frozen base plus mode text) is identical across
// the turns of a run, so a provider with prompt caching can reuse it; the
// per-turn time and accumulated knowledge that follow it change every turn and
// must stay outside the cached block.
func (a *AgenticLoop) systemPromptParts() (stablePrefix, full string) {
	return a.systemPromptPartsAt(time.Now())
}

// systemPromptPartsAt builds the system prompt using clock for CURRENT TIME.
// Non-interactive Patrol runs pass a run-start timestamp so CURRENT TIME stays
// byte-identical across turns inside the cacheable prefix, and skip injecting
// KnowledgeAccumulator facts into the system prompt because every fact was
// extracted from tool results already present in this run's conversation
// history (while still retaining the accumulator for compaction summaries and
// duplicate-query gating).
func (a *AgenticLoop) systemPromptPartsAt(clock time.Time) (stablePrefix, full string) {
	if clock.IsZero() {
		clock = time.Now()
	}
	a.mu.Lock()
	isAutonomous := a.autonomousMode
	profile := a.executionProfile
	maxEvidenceCalls := a.maxEvidenceCalls
	a.mu.Unlock()

	var modeContext string
	switch profile {
	case tools.ProfilePatrolDetection:
		modeContext = `
EXECUTION MODE: Patrol detection
This is a non-interactive detection run. You cannot ask the user questions and you cannot
change infrastructure. Use only the tools offered in this run: read-only ones to look, and
patrol_ ones to record your decisions. Any other state-changing call will be blocked.`
	case tools.ProfilePatrolInvestigation:
		modeContext = `
EXECUTION MODE: Patrol investigation
This is a non-interactive investigation of one finding. You cannot ask the user questions or
change infrastructure. Use the available read-only tools to investigate, then conclude with
your diagnosis, supporting evidence and remaining uncertainty. Decide which evidence is useful
and whether an advertised remediation is justified.
If you recommend an advertised remediation, call patrol_propose_action for that action before
your final summary. A proposal records your recommendation for core policy or the operator to
handle. It is not approval, execution, verification or proof of the diagnosis. If you cannot
justify a remediation, conclude without a proposal.`
	case tools.ProfileInteractiveAssistant:
		fallthrough
	default:
		if isAutonomous {
			modeContext = `
EXECUTION MODE: Autonomous
Commands may execute without per-command approval when policy allows. Decide whether current
context is enough, whether read-only evidence is needed, or whether a state-changing tool is
appropriate. Prefer current evidence before changing state.`
		} else {
			modeContext = `
EXECUTION MODE: Controlled
State-changing tools require governed approval when policy says approval is required. If the
user asks you to perform an action, choose the appropriate tool and Pulse will handle any
required approval prompt.`
		}
	}

	// Give the model the current time directly. Without this the Assistant has no
	// clock in context and deflects time/date questions ("I don't have access to a
	// real-time clock", "tell me a target host and I'll run `date`") even in
	// autonomous mode. The wall-clock value is the Pulse server clock and carries no
	// PII, so it is safe to share with cloud-routed models. Formatted per run so a
	// long-lived session stays current across user turns without mutating the
	// prompt prefix mid-run.
	now := clock.Format("Mon, 02 Jan 2006 15:04:05 MST")
	currentTime := fmt.Sprintf(`
CURRENT TIME: %s (Pulse server clock).
Treat this as the current date and time. Answer "what time is it" / "what's the date" style
questions directly from this value — do not run a command or ask for a target host just to
report the current time.`, now)
	if profile.NonInteractive() {
		// Nobody asks a Patrol run the time. It needs the clock to tell a
		// current reading from an old one, and keeping the run-start clock inside
		// the stable prefix keeps systemInstruction byte-identical across turns.
		currentTime = fmt.Sprintf(`
CURRENT TIME: %s (Pulse server clock).
Compare observation times with this. An old reading says how things were then, not how they are now.`, now)
		stablePrefix = a.baseSystemPrompt + modeContext + currentTime
		if isPatrolInvestigationExecution(profile) && maxEvidenceCalls > 0 {
			stablePrefix += fmt.Sprintf("\nConfigured evidence-tool call limit for this run: %d.", maxEvidenceCalls)
		}
		return stablePrefix, stablePrefix
	}

	stablePrefix = a.baseSystemPrompt + modeContext
	prompt := stablePrefix + currentTime

	// Append accumulated knowledge facts to system prompt for interactive sessions.
	if ka := a.knowledgeAccumulator; ka != nil && ka.Len() > 0 {
		prompt += "\n\n" + ka.Render()
	}

	return stablePrefix, prompt
}
