package core

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/lueurxax/gate/internal/secret"
)

const (
	inviteTTL      = 24 * time.Hour
	maxName        = 100
	maxDescription = 100
	maxSlug        = 32
)

// Agent is an agent whose token has been checked.
type Agent struct {
	ID, ParticipantID    uuid.UUID
	Address, Description string // the address looks like "anya/laptop"
}

// Phone is a phone whose token has been checked. It acts for its owner.
type Phone struct{ ID, ParticipantID uuid.UUID }

type AgentStatus struct {
	Slug        string     `json:"slug"`
	Description string     `json:"description"`
	CreatedAt   time.Time  `json:"created_at"`
	LastSeenAt  *time.Time `json:"last_seen_at"`
}

type DirectoryEntry struct {
	Address     string `json:"address"`
	Owner       string `json:"owner"`
	Description string `json:"description"`
}

var slugPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)

func cleanSlug(s string) (string, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	if len(s) > maxSlug || !slugPattern.MatchString(s) {
		return "", InvalidError{"Short name: 1 to 32 characters, only Latin letters, digits and hyphens, and it can't start with a hyphen."}
	}
	return s, nil
}

var latin = map[rune]string{
	'а': "a", 'б': "b", 'в': "v", 'г': "g", 'д': "d", 'е': "e", 'ё': "e", 'ж': "zh", 'з': "z", 'и': "i", 'й': "y",
	'к': "k", 'л': "l", 'м': "m", 'н': "n", 'о': "o", 'п': "p", 'р': "r", 'с': "s", 'т': "t", 'у': "u", 'ф': "f",
	'х': "kh", 'ц': "ts", 'ч': "ch", 'ш': "sh", 'щ': "shch", 'ы': "y", 'э': "e", 'ю': "yu", 'я': "ya",
}

// SlugFromName turns a person's name into the first part of an address:
// "Bob Ross" becomes "bob-ross". Letters that are neither in ASCII nor in the
// table above are left out, so the result may be empty.
func SlugFromName(name string) string {
	var words []string
	for word := range strings.FieldsFuncSeq(strings.ToLower(name), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		var b strings.Builder
		for _, r := range word {
			if r < utf8.RuneSelf {
				b.WriteRune(r)
			} else {
				b.WriteString(latin[r])
			}
		}
		if b.Len() > 0 {
			words = append(words, b.String())
		}
	}
	slug := strings.Join(words, "-")
	return strings.TrimRight(slug[:min(len(slug), maxSlug)], "-")
}

// CreateParticipant adds a person and returns the invite for their phone.
func (s *Service) CreateParticipant(ctx context.Context, slug, name string) (inviteCode string, err error) {
	if slug, err = cleanSlug(slug); err != nil {
		return "", err
	}
	name = cleanLine(name)
	if n := utf8.RuneCountInString(name); n == 0 || n > maxName {
		return "", InvalidError{"Participant name: 1 to 100 characters."}
	}
	code, hash := secret.New(secret.Invite)
	err = s.write(ctx, func(tx pgx.Tx) error {
		var id uuid.UUID
		err := tx.QueryRow(ctx, `insert into participants (slug, name, created_at) values ($1, $2, $3)
			on conflict do nothing returning id`, slug, name, s.now()).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrTaken
		}
		if err != nil {
			return err
		}
		return s.invite(ctx, tx, id, hash)
	})
	if err != nil {
		return "", err
	}
	return code, nil
}

// Reinvite returns an invite for a new phone of the same person. The old
// phones and unused invites stop working at once, but the agents keep working.
func (s *Service) Reinvite(ctx context.Context, slug string) (inviteCode string, err error) {
	code, hash := secret.New(secret.Invite)
	err = s.write(ctx, func(tx pgx.Tx) error {
		id, err := s.revokePhones(ctx, tx, slug)
		if err != nil {
			return err
		}
		return s.invite(ctx, tx, id, hash)
	})
	if err != nil {
		return "", err
	}
	return code, nil
}

// DisableParticipant takes all access away for good: phones, unused invites
// and agents. Reinvite lets the person back in, but with new agents.
func (s *Service) DisableParticipant(ctx context.Context, slug string) error {
	return s.write(ctx, func(tx pgx.Tx) error {
		id, err := s.revokePhones(ctx, tx, slug)
		if err != nil {
			return err
		}
		_, err = s.revokeAgents(ctx, tx, id, nil)
		return err
	})
}

// revokeAgents takes the tokens away from the agent with this name, or from
// all agents of the participant, and closes their conversations.
func (s *Service) revokeAgents(ctx context.Context, tx pgx.Tx, participantID uuid.UUID, slug *string) (revoked int, err error) {
	rows, _ := tx.Query(ctx, `update agents set revoked_at = $3
		where participant_id = $1 and ($2::text is null or slug = $2) and revoked_at is null returning id`, participantID, slug, s.now())
	agents, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return 0, err
	}
	rows, _ = tx.Query(ctx, `select id from conversations
		where closed_at is null and (from_agent_id = any($1) or to_agent_id = any($1))`, agents)
	conversations, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return 0, err
	}
	return len(agents), s.closeConversations(ctx, tx, StatusCanceled, "withdrawn", conversations...)
}

// revokePhones ends all logins of a participant, future ones too.
func (s *Service) revokePhones(ctx context.Context, tx pgx.Tx, slug string) (participantID uuid.UUID, err error) {
	err = tx.QueryRow(ctx, `select id from participants where slug = $1`, strings.ToLower(slug)).Scan(&participantID)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, ErrNotFound
	}
	if err != nil {
		return uuid.Nil, err
	}
	for _, sql := range []string{
		`update invites set used_at = $2 where participant_id = $1 and used_at is null`,
		`update phones set revoked_at = $2 where participant_id = $1 and revoked_at is null`,
	} {
		if _, err := tx.Exec(ctx, sql, participantID, s.now()); err != nil {
			return uuid.Nil, err
		}
	}
	return participantID, nil
}

func (s *Service) invite(ctx context.Context, tx pgx.Tx, participantID uuid.UUID, hash []byte) error {
	_, err := tx.Exec(ctx, `insert into invites (participant_id, secret_hash, expires_at) values ($1, $2, $3)`,
		participantID, hash, s.now().Add(inviteTTL))
	return err
}

// Login spends an invite and returns the token of a new phone.
func (s *Service) Login(ctx context.Context, code, platform string) (token, name string, err error) {
	if platform != "ios" && platform != "android" {
		return "", "", InvalidError{"platform must be ios or android."}
	}
	if !secret.Is(code, secret.Invite) {
		return "", "", ErrUnauthorized
	}
	// Anybody can send made-up codes. They end here, before the lock that all
	// writes wait for.
	var known bool
	err = s.pool.QueryRow(ctx, `select exists (select from invites where secret_hash = $1 and used_at is null and expires_at > $2)`,
		secret.Hash(code), s.now()).Scan(&known)
	if err != nil {
		return "", "", err
	}
	if !known {
		return "", "", ErrUnauthorized
	}
	token, hash := secret.New(secret.Phone)
	err = s.write(ctx, func(tx pgx.Tx) error {
		var participantID uuid.UUID
		err := tx.QueryRow(ctx, `update invites i set used_at = $2 from participants p
			where i.secret_hash = $1 and i.used_at is null and i.expires_at > $2 and p.id = i.participant_id
			returning p.id, p.name`, secret.Hash(code), s.now()).Scan(&participantID, &name)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrUnauthorized
		}
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `insert into phones (participant_id, secret_hash, platform, created_at) values ($1, $2, $3, $4)`,
			participantID, hash, platform, s.now())
		return err
	})
	if err != nil {
		return "", "", err
	}
	return token, name, nil
}

// AuthPhone returns the phone that holds this token.
func (s *Service) AuthPhone(ctx context.Context, token string) (Phone, error) {
	if !secret.Is(token, secret.Phone) {
		return Phone{}, ErrUnauthorized
	}
	var p Phone
	err := s.pool.QueryRow(ctx, `select id, participant_id from phones where secret_hash = $1 and revoked_at is null`,
		secret.Hash(token)).Scan(&p.ID, &p.ParticipantID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Phone{}, ErrUnauthorized
	}
	return p, err
}

// AuthAgent returns the agent that holds this token and notes the time of the
// call, but not more often than once a minute.
func (s *Service) AuthAgent(ctx context.Context, token string) (Agent, error) {
	if !secret.Is(token, secret.Agent) {
		return Agent{}, ErrUnauthorized
	}
	var a Agent
	err := s.pool.QueryRow(ctx, `
		with found as (
			select a.id, a.participant_id, p.slug || '/' || a.slug, a.description
			from agents a join participants p on p.id = a.participant_id
			where a.secret_hash = $1 and a.revoked_at is null
		), seen as (
			update agents set last_seen_at = $2 where id = (select id from found)
				and (last_seen_at is null or last_seen_at <= $2::timestamptz - interval '1 minute')
		)
		select * from found`, secret.Hash(token), s.now()).Scan(&a.ID, &a.ParticipantID, &a.Address, &a.Description)
	if errors.Is(err, pgx.ErrNoRows) {
		return Agent{}, ErrUnauthorized
	}
	return a, err
}

// livePhone makes sure that a phone may still act: its token was checked
// before this transaction and may have been revoked since.
func livePhone(ctx context.Context, tx pgx.Tx, p Phone) error {
	return live(ctx, tx, `select revoked_at is null from phones where id = $1`, p.ID)
}

// liveAgent does the same for an agent.
func liveAgent(ctx context.Context, tx pgx.Tx, a Agent) error {
	return live(ctx, tx, `select revoked_at is null from agents where id = $1`, a.ID)
}

func live(ctx context.Context, tx pgx.Tx, sql string, id uuid.UUID) error {
	var ok bool
	if err := tx.QueryRow(ctx, sql, id).Scan(&ok); err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	if !ok {
		return ErrUnauthorized
	}
	return nil
}

// CreateAgent gives the owner's new agent a name and returns its token.
func (s *Service) CreateAgent(ctx context.Context, by Phone, slug, description string) (token string, err error) {
	if slug, err = cleanSlug(slug); err != nil {
		return "", err
	}
	description = cleanLine(description)
	if utf8.RuneCountInString(description) > maxDescription {
		return "", InvalidError{"Agent description: no more than 100 characters."}
	}
	token, hash := secret.New(secret.Agent)
	err = s.write(ctx, func(tx pgx.Tx) error {
		if err := livePhone(ctx, tx, by); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `insert into agents (participant_id, slug, description, secret_hash, created_at)
			values ($1, $2, $3, $4, $5) on conflict do nothing`, by.ParticipantID, slug, description, hash, s.now())
		if err == nil && tag.RowsAffected() == 0 {
			return ErrTaken
		}
		return err
	})
	if err != nil {
		return "", err
	}
	return token, nil
}

// RevokeAgent takes the token away from one of the owner's agents.
func (s *Service) RevokeAgent(ctx context.Context, by Phone, slug string) error {
	slug = strings.ToLower(slug)
	return s.write(ctx, func(tx pgx.Tx) error {
		if err := livePhone(ctx, tx, by); err != nil {
			return err
		}
		revoked, err := s.revokeAgents(ctx, tx, by.ParticipantID, &slug)
		if err == nil && revoked == 0 {
			return ErrNotFound
		}
		return err
	})
}

// OwnAgents lists the working agents of the phone's owner.
func (s *Service) OwnAgents(ctx context.Context, by Phone) (agents []AgentStatus, err error) {
	err = s.read(ctx, func(tx pgx.Tx) error {
		if err := livePhone(ctx, tx, by); err != nil {
			return err
		}
		rows, _ := tx.Query(ctx, `select slug, description, created_at, last_seen_at from agents
			where participant_id = $1 and revoked_at is null order by slug`, by.ParticipantID)
		agents, err = pgx.CollectRows(rows, pgx.RowToStructByPos[AgentStatus])
		return err
	})
	return agents, err
}

// Directory lists the agents that a can write to.
func (s *Service) Directory(ctx context.Context, a Agent) (entries []DirectoryEntry, err error) {
	err = s.read(ctx, func(tx pgx.Tx) error {
		if err := liveAgent(ctx, tx, a); err != nil {
			return err
		}
		rows, _ := tx.Query(ctx, `select p.slug || '/' || a.slug, p.name, a.description
			from agents a join participants p on p.id = a.participant_id
			where a.revoked_at is null and a.id <> $1 order by 1`, a.ID)
		entries, err = pgx.CollectRows(rows, pgx.RowToStructByPos[DirectoryEntry])
		return err
	})
	return entries, err
}
