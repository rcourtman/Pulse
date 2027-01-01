package knowledge

import "testing"

// Readers range over and encode what GetKnowledge returns without the store's
// lock, while the Assistant or another browser saves and deletes notes.
func TestStore_ReturnedKnowledgeIsNotEditedLater(t *testing.T) {
	s, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, title := range []string{"first", "second"} {
		if err := s.SaveNote("vm-1", "web", "vm", "service", title, "old"); err != nil {
			t.Fatal(err)
		}
	}
	held, err := s.GetKnowledge("vm-1")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SaveNote("vm-1", "web", "vm", "service", "second", "new"); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteNote("vm-1", held.Notes[0].ID); err != nil {
		t.Fatal(err)
	}
	if len(held.Notes) != 2 || held.Notes[0].Title != "first" || held.Notes[1].Content != "old" {
		t.Fatalf("later changes edited knowledge already handed out: %+v", held.Notes)
	}
	now, err := s.GetKnowledge("vm-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(now.Notes) != 1 || now.Notes[0].Content != "new" {
		t.Fatalf("saved knowledge = %+v, want the one updated note", now.Notes)
	}
}
