package state

import (
	"reflect"
	"testing"
	"time"
)

func TestLoadMissingReturnsEmpty(t *testing.T) {
	dir := t.TempDir()
	st, err := Load(dir)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if st.Version != CurrentVersion {
		t.Fatalf("version = %d, want %d", st.Version, CurrentVersion)
	}
	if st.ManagedLinks == nil || st.Contexts == nil || st.ActiveProfiles == nil {
		t.Fatalf("expected non-nil maps and slices")
	}
}

func TestSaveAndLoadRoundtrip(t *testing.T) {
	dir := t.TempDir()
	st := NewEmpty()
	st.AddActiveProfile("sketch")
	st.AddActiveProfile("local-gpu")
	st.AddActiveProfile("sketch") // duplicate

	now := time.Now().UTC().Truncate(time.Second)
	st.ManagedLinks["assets/fonts"] = ManagedLink{
		Local:     "assets/fonts",
		RawTarget: "~/Creative/Fonts",
		Target:    "/Users/test/Creative/Fonts",
		Profile:   "sketch",
		CreatedAt: now,
	}

	if err := Save(dir, st); err != nil {
		t.Fatalf("Save failed: %v", err)
	}

	loaded, err := Load(dir)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}

	wantProfiles := []string{"local-gpu", "sketch"}
	if !reflect.DeepEqual(loaded.ActiveProfiles, wantProfiles) {
		t.Fatalf("ActiveProfiles = %v, want %v", loaded.ActiveProfiles, wantProfiles)
	}
	if !reflect.DeepEqual(loaded.ManagedLinks, st.ManagedLinks) {
		t.Fatalf("ManagedLinks mismatch:\ngot:  %+v\nwant: %+v", loaded.ManagedLinks, st.ManagedLinks)
	}

	loaded.RemoveActiveProfile("sketch")
	if loaded.HasActiveProfile("sketch") {
		t.Fatalf("expected sketch to be removed")
	}
}
