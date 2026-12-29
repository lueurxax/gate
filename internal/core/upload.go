package core

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/lueurxax/gate/internal/secret"
)

const (
	uploadTTL  = 15 * time.Minute
	maxUploads = 20 // unused links of one agent
)

// PrepareUpload makes a link for one file. The ID goes into a Draft.
func (s *Service) PrepareUpload(ctx context.Context, a Agent) (uploadID, uploadSecret string, err error) {
	link, hash := secret.New(secret.Upload)
	err = s.write(ctx, func(tx pgx.Tx) error {
		if err := liveAgent(ctx, tx, a); err != nil {
			return err
		}
		var unused int
		if err := tx.QueryRow(ctx, `select count(*) from uploads where agent_id = $1 and used_at is null and expires_at > $2`,
			a.ID, s.now()).Scan(&unused); err != nil {
			return err
		}
		if unused >= maxUploads {
			return InvalidError{"You have too many unused uploads. Send one of them, or wait 15 minutes."}
		}
		return tx.QueryRow(ctx, `insert into uploads (agent_id, secret_hash, expires_at) values ($1, $2, $3) returning id::text`,
			a.ID, hash, s.now().Add(uploadTTL)).Scan(&uploadID)
	})
	if err != nil {
		return "", "", err
	}
	return uploadID, link, nil
}

// awaited finds an upload that still takes a file: $1 is the hash of its link,
// $2 is the time.
const awaited = `u.secret_hash = $1 and u.body is null and u.expires_at > $2 and a.id = u.agent_id and a.revoked_at is null`

// CheckUpload says whether a link still takes a file. It lets the server
// refuse strangers before it reads what they send.
func (s *Service) CheckUpload(ctx context.Context, uploadSecret string) error {
	if !secret.Is(uploadSecret, secret.Upload) {
		return ErrNotFound
	}
	var found bool
	err := s.pool.QueryRow(ctx, `select exists (select from uploads u, agents a where `+awaited+`)`, secret.Hash(uploadSecret), s.now()).Scan(&found)
	if err == nil && !found {
		return ErrNotFound
	}
	return err
}

// PutUpload stores the file that arrived by a link. A refused file doesn't
// spend the link.
func (s *Service) PutUpload(ctx context.Context, uploadSecret string, body []byte) error {
	if !secret.Is(uploadSecret, secret.Upload) {
		return ErrNotFound
	}
	if len(body) > MaxText {
		return InvalidError{"The file is larger than 256 KB."}
	}
	if !utf8.Valid(body) || bytes.IndexByte(body, 0) >= 0 {
		return InvalidError{"This is not UTF-8 text. Upload a markdown file."}
	}
	text := cleanText(string(body))
	if strings.TrimSpace(text) == "" {
		return InvalidError{"The file is empty."}
	}
	return s.write(ctx, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `update uploads u set body = $3 from agents a where `+awaited, secret.Hash(uploadSecret), s.now(), text)
		if err == nil && tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return err
	})
}

type upload struct {
	id   uuid.UUID
	text string
	used bool // already sent in some message
}

func (s *Service) findUpload(ctx context.Context, tx pgx.Tx, a Agent, id string) (upload, error) {
	unknown := InvalidError{"This upload_id is unknown or older than 15 minutes. Call prepare_upload again."}
	u := upload{}
	var err error
	if u.id, err = uuid.Parse(id); err != nil {
		return upload{}, unknown
	}
	var text *string
	err = tx.QueryRow(ctx, `select body, used_at is not null from uploads where id = $1 and agent_id = $2 and expires_at > $3`,
		u.id, a.ID, s.now()).Scan(&text, &u.used)
	if errors.Is(err, pgx.ErrNoRows) {
		return upload{}, unknown
	}
	if err != nil {
		return upload{}, err
	}
	if text == nil {
		return upload{}, InvalidError{"No file has arrived for this upload_id yet. Run the command from prepare_upload first."}
	}
	u.text = *text
	return u, nil
}
