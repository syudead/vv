package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/syudead/vv/internal/domain"
)

const (
	ollamaEndpointKey = "ollama.endpoint"
	ollamaModelKey    = "ollama.model"
	// Absent or empty until the owner saves a generation model.
	ollamaGenerationModelKey = "ollama.generation_model"
	// Read legacy connection keys only when the current keys are absent.
	legacyOllamaEndpointKey = "auto_tag.endpoint"
	legacyOllamaModelKey    = "auto_tag.model"
)

// OllamaSettings leaves absent values empty; the provider adapter fills its own defaults.
func (s *SettingsStore) OllamaSettings(ctx context.Context) (domain.OllamaSettings, error) {
	settings, _, err := ollamaConnection(ctx, s.db.sql)
	return settings, err
}

// OllamaConnectionSaved distinguishes saved settings, including legacy keys, from default values.
func (s *SettingsStore) OllamaConnectionSaved(ctx context.Context) (bool, error) {
	_, saved, err := ollamaConnection(ctx, s.db.sql)
	return saved, err
}

// SavedOllamaSettings reads the settings and saved flag in one snapshot.
func (s *SettingsStore) SavedOllamaSettings(ctx context.Context) (domain.OllamaSettings, bool, error) {
	tx, err := s.db.read.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return domain.OllamaSettings{}, false, fmt.Errorf("cannot start reading the Ollama settings: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	settings, saved, err := ollamaConnection(ctx, tx)
	if err != nil {
		return domain.OllamaSettings{}, false, err
	}
	if err := tx.Commit(); err != nil {
		return domain.OllamaSettings{}, false, fmt.Errorf("cannot finish reading the Ollama settings: %w", err)
	}
	return settings, saved, nil
}

// Include legacy keys when detecting a saved connection; absent values stay empty.
func ollamaConnection(ctx context.Context, q rowQueryer) (domain.OllamaSettings, bool, error) {
	var settings domain.OllamaSettings
	saved := false
	for _, item := range []struct {
		keys   []string
		target *string
		marks  bool
	}{
		{[]string{ollamaEndpointKey, legacyOllamaEndpointKey}, &settings.Endpoint, true},
		{[]string{ollamaModelKey, legacyOllamaModelKey}, &settings.Model, false},
		{[]string{ollamaGenerationModelKey}, &settings.GenerationModel, false},
	} {
		for _, key := range item.keys {
			value, found, err := readSetting(ctx, q, key)
			if err != nil {
				return domain.OllamaSettings{}, false, err
			}
			if found {
				*item.target = value
				saved = saved || item.marks
				break
			}
		}
	}
	return settings, saved, nil
}

// SaveOllamaSettings expects values normalized by domain.NormalizeOllamaSettings.
func (s *SettingsStore) SaveOllamaSettings(ctx context.Context, settings domain.OllamaSettings) error {
	return writeSettings(ctx, s.db.sql, []settingValue{
		{ollamaEndpointKey, settings.Endpoint},
		{ollamaModelKey, settings.Model},
		{ollamaGenerationModelKey, settings.GenerationModel},
	})
}

// Keep keys separate from values so diagnostics cannot accidentally expose secrets.
type settingValue struct {
	key   string
	value string
}

// Write settings atomically; errors include keys but never values.
func writeSettings(ctx context.Context, q *sql.DB, values []settingValue) error {
	tx, err := q.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	now := time.Now().Unix()
	for _, setting := range values {
		if _, err := tx.ExecContext(ctx, `
			insert into settings (key, value, updated_at) values (?, ?, ?)
			on conflict (key) do update set value = excluded.value, updated_at = excluded.updated_at`,
			setting.key, setting.value, now); err != nil {
			return fmt.Errorf("cannot save setting %s: %w", setting.key, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("cannot save settings: %w", err)
	}
	return nil
}
