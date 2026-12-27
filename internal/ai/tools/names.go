package tools

import (
	"sync"

	"github.com/rcourtman/pulse-go-rewrite/internal/agentcapabilities"
)

// AssistantProviderToolNameCatalog returns the registry-backed provider-tool
// name catalog for the native Assistant surface, including native provider
// tools such as pulse_question.
func AssistantProviderToolNameCatalog() agentcapabilities.ProviderToolNameCatalog {
	initKnownToolNames()
	return knownToolNameCatalog
}

var (
	knownToolNamesOnce   sync.Once
	knownToolNameCatalog agentcapabilities.ProviderToolNameCatalog
)

func initKnownToolNames() {
	knownToolNamesOnce.Do(func() {
		e := NewPulseToolExecutor(ExecutorConfig{})
		knownToolNameCatalog = agentcapabilities.NewAssistantProviderToolNameCatalog(e.registry.allNames())
	})
}
