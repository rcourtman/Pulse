package api

import (
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/agentexec"
	"github.com/rcourtman/pulse-go-rewrite/internal/api/agenttokens"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
)

// The command channel runs commands on the host as root, and the proxy channel
// reads through the host's Proxmox credentials. A token that lacks the scope,
// is out of date or is not this host's must not open either, and a token that
// becomes so must lose the channel it already has.
func TestAgentChannelsAdmitOnlyTheirOwnCurrentToken(t *testing.T) {
	const (
		raw   = "agent-command-channel.12345678"
		agent = "machine"
		host  = "pve1"
	)
	type channel struct {
		name  string
		scope string
		role  string
		admit func(*Router, string, string, string) (agentexec.AgentAdmission, bool)
		keep  func(*Router, agentexec.AgentAdmission) bool
	}
	command := channel{"command", config.ScopeAgentExec, agenttokens.CredentialKindLegacyFullTrust, (*Router).admitAgentExecToken, (*Router).validateAgentExecSession}
	proxy := channel{"proxy", config.ScopeAgentReport, "", (*Router).admitProxmoxProxyToken, (*Router).validateProxmoxProxySession}

	for _, tc := range []struct {
		name string
		// change alters the one token, or removes it by leaving it out.
		change func(*config.APITokenRecord) []config.APITokenRecord
		// only limits the case to one channel.
		only string
	}{
		{name: "revoked", change: func(*config.APITokenRecord) []config.APITokenRecord { return nil }},
		{name: "rotated", change: func(r *config.APITokenRecord) []config.APITokenRecord {
			r.Hash = "sha256:rotated"
			return []config.APITokenRecord{*r}
		}},
		{name: "expired", change: func(r *config.APITokenRecord) []config.APITokenRecord {
			r.ExpiresAt = new(time.Now().Add(-time.Minute))
			return []config.APITokenRecord{*r}
		}},
		{name: "without the scope", change: func(r *config.APITokenRecord) []config.APITokenRecord {
			r.Scopes = []string{config.ScopeAgentConfigRead, config.ScopeAgentManage, config.ScopeSettingsWrite}
			return []config.APITokenRecord{*r}
		}},
		{name: "reporting scope only", only: "command", change: func(r *config.APITokenRecord) []config.APITokenRecord {
			r.Scopes = []string{config.ScopeAgentReport}
			// A token from before roles; a role has its own scope rules.
			delete(r.Metadata, agenttokens.RuntimeRoleMetadataKey)
			return []config.APITokenRecord{*r}
		}},
		{name: "another machine's", change: func(r *config.APITokenRecord) []config.APITokenRecord {
			r.Metadata["bound_agent_id"] = "another-machine"
			return []config.APITokenRecord{*r}
		}},
		{name: "two organizations'", change: func(r *config.APITokenRecord) []config.APITokenRecord {
			r.OrgIDs = []string{"org-a", "org-b"}
			return []config.APITokenRecord{*r}
		}},
		{name: "a monitoring collector's", only: "command", change: func(r *config.APITokenRecord) []config.APITokenRecord {
			r.Metadata[agenttokens.RuntimeRoleMetadataKey] = agenttokens.CredentialKindMonitoringCollector
			return []config.APITokenRecord{*r}
		}},
		{name: "claimed by another token too", change: func(r *config.APITokenRecord) []config.APITokenRecord {
			other := newTokenRecord(t, "agent-other-token.12345678", r.Scopes, map[string]string{
				"bound_agent_id": agent, "bound_hostname": host, agentExecBindingVersionKey: agentExecBindingVersion,
				agenttokens.RuntimeRoleMetadataKey: r.Metadata[agenttokens.RuntimeRoleMetadataKey],
			})
			return []config.APITokenRecord{*r, other}
		}},
	} {
		for _, ch := range []channel{command, proxy} {
			if tc.only != "" && tc.only != ch.name {
				continue
			}
			t.Run(ch.name+"/"+tc.name, func(t *testing.T) {
				cfg := &config.Config{APITokens: []config.APITokenRecord{
					newTokenRecord(t, raw, []string{ch.scope}, map[string]string{
						"bound_agent_id": agent, "bound_hostname": host, agentExecBindingVersionKey: agentExecBindingVersion,
						agenttokens.RuntimeRoleMetadataKey: ch.role,
					}),
				}}
				router := &Router{config: cfg}
				admission, ok := ch.admit(router, raw, agent, host)
				if !ok || !ch.keep(router, admission) {
					t.Fatalf("the agent's own token was refused: admitted %v", ok)
				}
				if _, ok := ch.admit(router, raw, "another-machine", host); ok {
					t.Error("the token opened a channel for another machine")
				}

				cfg.APITokens = tc.change(&cfg.APITokens[0])
				if ch.keep(router, admission) {
					t.Error("the open channel outlived the change to its token")
				}
				if _, ok := ch.admit(router, raw, agent, host); ok {
					t.Error("the changed token opened a channel")
				}
			})
		}
	}
}
