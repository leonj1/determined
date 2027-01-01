package clients

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"determined/src/models"
)

// OsDocumentStore installs knowledge documents on the real filesystem.
type OsDocumentStore struct{}

// NewOsDocumentStore constructs an OsDocumentStore.
func NewOsDocumentStore() OsDocumentStore { return OsDocumentStore{} }

// Replace creates the parent directory and overwrites the destination.
func (s OsDocumentStore) Replace(
	path models.DestinationPath,
	content models.DocumentContent,
) error {
	return s.ReplaceAll([]models.DocumentReplacement{{Destination: path, Content: content}})
}

// ReplaceAll stages every document in its destination directory before
// changing any destination. If a later rename fails, earlier destinations are
// restored to their previous contents.
func (s OsDocumentStore) ReplaceAll(replacements []models.DocumentReplacement) error {
	staged, err := stageDocuments(replacements)
	if err != nil {
		cleanupStagedDocuments(staged)
		return err
	}
	snapshots, err := snapshotDestinations(staged)
	if err != nil {
		cleanupStagedDocuments(staged)
		return err
	}
	for index := range staged {
		if err := os.Rename(staged[index].temp, staged[index].destination); err != nil {
			rollbackErr := restoreDestinations(staged[:index], snapshots[:index])
			cleanupStagedDocuments(staged[index:])
			if rollbackErr != nil {
				return fmt.Errorf("write %s: %w (restore earlier documents: %v)",
					staged[index].destination, err, rollbackErr)
			}
			return fmt.Errorf("write %s: %w", staged[index].destination, err)
		}
		staged[index].temp = ""
	}
	return nil
}

type stagedDocument struct {
	destination string
	temp        string
}

type destinationSnapshot struct {
	existed bool
	content []byte
	mode    os.FileMode
}

func stageDocuments(replacements []models.DocumentReplacement) ([]stagedDocument, error) {
	staged := make([]stagedDocument, 0, len(replacements))
	for _, replacement := range replacements {
		destination := string(replacement.Destination)
		directory := filepath.Dir(destination)
		if err := os.MkdirAll(directory, 0o755); err != nil {
			return staged, fmt.Errorf("write %s: %w", replacement.Destination, err)
		}
		temp, err := os.CreateTemp(directory, ".determined-init-*")
		if err != nil {
			return staged, fmt.Errorf("write %s: %w", replacement.Destination, err)
		}
		tempPath := temp.Name()
		staged = append(staged, stagedDocument{destination: destination, temp: tempPath})
		if err := writeStagedFile(temp, replacement.Content, 0o644); err != nil {
			return staged, fmt.Errorf("write %s: %w", replacement.Destination, err)
		}
	}
	return staged, nil
}

func writeStagedFile(file *os.File, content []byte, mode os.FileMode) error {
	_, writeErr := file.Write(content)
	chmodErr := file.Chmod(mode)
	closeErr := file.Close()
	if writeErr != nil {
		return writeErr
	}
	if chmodErr != nil {
		return chmodErr
	}
	return closeErr
}

func snapshotDestinations(staged []stagedDocument) ([]destinationSnapshot, error) {
	snapshots := make([]destinationSnapshot, len(staged))
	for index, document := range staged {
		snapshot, err := snapshotDestination(document.destination)
		if err != nil {
			return snapshots, fmt.Errorf("write %s: %w", document.destination, err)
		}
		snapshots[index] = snapshot
	}
	return snapshots, nil
}

func snapshotDestination(path string) (destinationSnapshot, error) {
	info, err := os.Stat(path)
	if os.IsNotExist(err) {
		return destinationSnapshot{}, nil
	}
	if err != nil {
		return destinationSnapshot{}, err
	}
	if info.IsDir() {
		return destinationSnapshot{existed: true, mode: info.Mode()}, nil
	}
	content, err := os.ReadFile(path)
	if err != nil {
		return destinationSnapshot{}, err
	}
	return destinationSnapshot{existed: true, content: content, mode: info.Mode()}, nil
}

func restoreDestinations(staged []stagedDocument, snapshots []destinationSnapshot) error {
	restoreErrors := make([]error, 0)
	for index := len(staged) - 1; index >= 0; index-- {
		if err := restoreDestination(staged[index].destination, snapshots[index]); err != nil {
			restoreErrors = append(restoreErrors,
				fmt.Errorf("restore %s: %w", staged[index].destination, err))
		}
	}
	return errors.Join(restoreErrors...)
}

func restoreDestination(path string, snapshot destinationSnapshot) error {
	if !snapshot.existed {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	directory := filepath.Dir(path)
	temp, err := os.CreateTemp(directory, ".determined-restore-*")
	if err != nil {
		return err
	}
	tempPath := temp.Name()
	if err := writeStagedFile(temp, snapshot.content, snapshot.mode.Perm()); err != nil {
		os.Remove(tempPath)
		return err
	}
	if err := os.Rename(tempPath, path); err != nil {
		os.Remove(tempPath)
		return err
	}
	return nil
}

func cleanupStagedDocuments(staged []stagedDocument) {
	for _, document := range staged {
		if document.temp == "" {
			continue
		}
		os.Remove(document.temp)
	}
}
