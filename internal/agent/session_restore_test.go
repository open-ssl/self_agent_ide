package agent

import "testing"

func restoreMgr(t *testing.T) *Manager {
	t.Setenv("HOME", t.TempDir())
	return New(nil, nil, nil, func(Event) {})
}

func findSummary(list []Summary, id string) *Summary {
	for i := range list {
		if list[i].ID == id {
			return &list[i]
		}
	}
	return nil
}

func TestRestoreEmptyChatSurvives(t *testing.T) {
	root := t.TempDir()
	m := restoreMgr(t)
	c := m.NewChat(root)
	m.writes.Wait()

	// A fresh manager (app restart) reads from disk only.
	m2 := New(nil, nil, nil, func(Event) {})
	if findSummary(m2.ListChats(root), c.ID) == nil {
		t.Fatal("empty chat disappeared from the list")
	}
	if got := m2.GetChat(c.ID); got == nil || got.ID != c.ID {
		t.Fatal("empty chat did not load")
	}
}

func TestRestoreArchivedStaysArchived(t *testing.T) {
	root := t.TempDir()
	m := restoreMgr(t)
	c := m.NewChat(root)
	m.ArchiveChat(c.ID, true)
	m.writes.Wait()

	m2 := New(nil, nil, nil, func(Event) {})
	s := findSummary(m2.ListChats(root), c.ID)
	if s == nil || !s.Archived {
		t.Fatalf("archived chat lost or unarchived: %+v", s)
	}
}

func TestRestoreDeletedDoesNotReturn(t *testing.T) {
	root := t.TempDir()
	m := restoreMgr(t)
	c := m.NewChat(root)
	m.writes.Wait()
	if err := m.DeleteChat(c.ID); err != nil {
		t.Fatal(err)
	}
	m.writes.Wait()

	m2 := New(nil, nil, nil, func(Event) {})
	if findSummary(m2.ListChats(root), c.ID) != nil {
		t.Fatal("deleted chat came back")
	}
}
