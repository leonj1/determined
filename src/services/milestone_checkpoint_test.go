package services_test

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"determined/src/clients"
	"determined/src/models"
	"determined/src/services"
)

// truncatingFileStore uses the real filesystem store but can simulate the
// failure that motivated issue #163: os.WriteFile truncates an existing file
// before the replacement content is fully written.
type truncatingFileStore struct {
	clients.OsFileStore
	failWrites bool
}

func (s *truncatingFileStore) Write(path, content string) error {
	if s.failWrites {
		if _, err := os.Stat(path); err == nil {
			_ = os.WriteFile(path, nil, 0o644)
		}
		return errors.New("file too large")
	}
	return s.OsFileStore.Write(path, content)
}

func TestFailedMilestoneSavePreservesLastCheckpoint(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "milestones.json")
	store := &truncatingFileStore{OsFileStore: clients.NewOsFileStore()}
	previous := models.MilestoneState{
		PlanRevision:     1,
		CurrentMilestone: 1,
		Milestones: map[string]models.MilestoneStatus{
			"1": {DefinitionHash: "hash", IntentChecked: true, ApprovedRevision: 1},
		},
	}
	if err := services.SaveMilestoneState(store, path, previous); err != nil {
		t.Fatalf("saving initial checkpoint: %v", err)
	}

	store.failWrites = true
	next := previous
	next.PlanRevision = 2
	if err := services.SaveMilestoneState(store, path, next); err == nil {
		t.Fatal("expected the oversized checkpoint save to fail")
	}

	loaded, found, err := services.LoadMilestoneState(store, path)
	if err != nil {
		t.Fatalf("loading the last checkpoint after a failed save: %v", err)
	}
	if !found {
		t.Fatal("expected the last checkpoint to still exist")
	}
	if !reflect.DeepEqual(loaded, previous) {
		t.Fatalf("loaded checkpoint = %#v, want last successful checkpoint %#v", loaded, previous)
	}
}
