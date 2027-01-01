package services

import (
	"context"
	"fmt"

	"determined/src/models"
)

// DocumentSource retrieves knowledge documents from the outside world.
type DocumentSource interface {
	Fetch(context.Context, models.DocumentURL) (models.DocumentContent, error)
}

// DocumentStore replaces local knowledge documents.
type DocumentStore interface {
	Replace(models.DestinationPath, models.DocumentContent) error
}

// BatchDocumentStore installs document replacements together, staging every
// replacement before changing any destination and restoring earlier writes when
// a later replacement fails.
type BatchDocumentStore interface {
	ReplaceAll([]models.DocumentReplacement) error
}

// InitializationService installs the personal knowledge documents.
type InitializationService struct {
	source DocumentSource
	store  DocumentStore
	cfg    models.InitializationConfig
}

// NewInitializationService wires an InitializationService from its dependencies.
func NewInitializationService(
	source DocumentSource,
	store DocumentStore,
	cfg models.InitializationConfig,
) *InitializationService {
	return &InitializationService{source: source, store: store, cfg: cfg}
}

// Run fetches every document before replacing any local destination.
func (s *InitializationService) Run(ctx context.Context) error {
	replacements := make([]models.DocumentReplacement, 0, len(s.cfg.Documents))
	for _, document := range s.cfg.Documents {
		content, err := s.source.Fetch(ctx, document.Source)
		if err != nil {
			return fmt.Errorf("fetch %s: %w", document.Source, err)
		}
		replacements = append(replacements, models.DocumentReplacement{
			Destination: document.Destination,
			Content:     content,
		})
	}
	if store, ok := s.store.(BatchDocumentStore); ok {
		return store.ReplaceAll(replacements)
	}
	for _, replacement := range replacements {
		if err := s.store.Replace(replacement.Destination, replacement.Content); err != nil {
			return fmt.Errorf("write %s: %w", replacement.Destination, err)
		}
	}
	return nil
}
