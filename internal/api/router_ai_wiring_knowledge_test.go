package api

import (
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/ai/knowledge"
)

// Asking Assistant to remember a second thing about a resource must not lose
// the first, or what the resource is called.
func TestAssistantRemembersMoreThanOneNoteAboutAResource(t *testing.T) {
	dir := t.TempDir()
	store, err := knowledge.NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SaveNote("vm-101", "web-server", "vm", "service", "Web", "nginx"); err != nil {
		t.Fatal(err)
	}
	provider := &knowledgeStoreProviderWrapper{store: store}
	for _, note := range []string{"Owned by the web team", "Rebooted on Sundays", "Rebooted on Sundays"} {
		if err := provider.SaveNote("vm-101", note, "purpose"); err != nil {
			t.Fatal(err)
		}
	}

	reopened, err := knowledge.NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, entry := range (&knowledgeStoreProviderWrapper{store: reopened}).GetKnowledge("vm-101", "purpose") {
		got = append(got, entry.Note)
	}
	if len(got) != 2 || got[0] != "Owned by the web team" || got[1] != "Rebooted on Sundays" {
		t.Errorf("remembered notes = %q, want both facts once each", got)
	}
	guest, err := reopened.GetKnowledge("vm-101")
	if err != nil {
		t.Fatal(err)
	}
	if guest.GuestName != "web-server" || guest.GuestType != "vm" {
		t.Errorf("resource is now %q (%q), want web-server (vm)", guest.GuestName, guest.GuestType)
	}
}
