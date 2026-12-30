package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/syudead/vv/internal/domain"
)

const webhookColumns = `id, url, events, enabled, secret, created_at`

// Webhooks lists every receiver, oldest first.
func (s *WebhookStore) Webhooks(ctx context.Context) ([]domain.Webhook, error) {
	rows, err := s.sql.QueryContext(ctx, `select `+webhookColumns+` from webhooks order by id`)
	if err != nil {
		return nil, fmt.Errorf("cannot list the webhooks: %w", err)
	}
	defer func() { _ = rows.Close() }()
	webhooks := []domain.Webhook{}
	for rows.Next() {
		webhook, err := scanWebhook(rows)
		if err != nil {
			return nil, fmt.Errorf("cannot list the webhooks: %w", err)
		}
		webhooks = append(webhooks, webhook)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("cannot list the webhooks: %w", err)
	}
	return webhooks, nil
}

func (s *WebhookStore) Webhook(ctx context.Context, id int64) (domain.Webhook, error) {
	return webhookRow(s.sql.QueryRowContext(ctx, `select `+webhookColumns+` from webhooks where id = ?`, id))
}

func (s *WebhookStore) AddWebhook(
	ctx context.Context, change domain.WebhookChange, secret string, now time.Time,
) (domain.Webhook, error) {
	events, err := json.Marshal(change.Events)
	if err != nil {
		return domain.Webhook{}, fmt.Errorf("cannot save the webhook: %w", err)
	}
	return webhookRow(s.sql.QueryRowContext(ctx, `insert into webhooks (url, events, enabled, secret, created_at)
		values (?, ?, ?, ?, ?) returning `+webhookColumns, change.URL, string(events), change.Enabled, secret, now.Unix()))
}

// UpdateWebhook keeps the signing key; a missing id is domain.ErrNotFound.
func (s *WebhookStore) UpdateWebhook(ctx context.Context, id int64, change domain.WebhookChange) (domain.Webhook, error) {
	events, err := json.Marshal(change.Events)
	if err != nil {
		return domain.Webhook{}, fmt.Errorf("cannot save the webhook: %w", err)
	}
	return webhookRow(s.sql.QueryRowContext(ctx, `update webhooks set url = ?, events = ?, enabled = ? where id = ?
		returning `+webhookColumns, change.URL, string(events), change.Enabled, id))
}

// DisableWebhook ignores a receiver whose URL changed after the refused delivery.
func (s *WebhookStore) DisableWebhook(ctx context.Context, id int64, url string) error {
	if _, err := s.sql.ExecContext(ctx, `update webhooks set enabled = 0 where id = ? and url = ?`, id, url); err != nil {
		return fmt.Errorf("cannot switch off the webhook: %w", err)
	}
	return nil
}

func (s *WebhookStore) DeleteWebhook(ctx context.Context, id int64) error {
	if _, err := s.sql.ExecContext(ctx, `delete from webhooks where id = ?`, id); err != nil {
		return fmt.Errorf("cannot delete the webhook: %w", err)
	}
	return nil
}

// WebhookVideos reads the videos the external API lists, with the values a notice depends on.
func (s *WebhookStore) WebhookVideos(ctx context.Context) ([]domain.WebhookVideo, error) {
	rows, err := s.read.QueryContext(ctx, `select videos.id, videos.content_key, coalesce(e.edited_at, 0)
		from videos left join video_edits e on e.content_key = videos.content_key
		where videos.content_key <> '' and `+listedFileVideoCondition("videos", domain.AudienceOwner)+`
		order by videos.added_at, videos.id`)
	if err != nil {
		return nil, fmt.Errorf("cannot read the videos for webhooks: %w", err)
	}
	defer func() { _ = rows.Close() }()
	videos := []domain.WebhookVideo{}
	for rows.Next() {
		var video domain.WebhookVideo
		if err := rows.Scan(&video.ID, &video.ContentKey, &video.EditedAt); err != nil {
			return nil, fmt.Errorf("cannot read the videos for webhooks: %w", err)
		}
		videos = append(videos, video)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("cannot read the videos for webhooks: %w", err)
	}
	return videos, nil
}

func webhookRow(row *sql.Row) (domain.Webhook, error) {
	webhook, err := scanWebhook(row)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Webhook{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.Webhook{}, fmt.Errorf("cannot read the webhook: %w", err)
	}
	return webhook, nil
}

func scanWebhook(row rowScanner) (domain.Webhook, error) {
	var (
		webhook domain.Webhook
		events  string
		created int64
	)
	if err := row.Scan(&webhook.ID, &webhook.URL, &events, &webhook.Enabled, &webhook.Secret, &created); err != nil {
		return domain.Webhook{}, err
	}
	if err := json.Unmarshal([]byte(events), &webhook.Events); err != nil {
		return domain.Webhook{}, err
	}
	webhook.CreatedAt = time.Unix(created, 0)
	return webhook, nil
}
