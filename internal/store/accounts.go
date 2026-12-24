package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"errors"
	"time"
)

// ErrEmailTaken means there already is an account with that email address.
var ErrEmailTaken = errors.New("there is already an account with that email address")

const (
	// sessionLength is how long someone stays logged in without visiting.
	sessionLength = 30 * 24 * time.Hour
	// Visits extend the session, but at most this often, to save writes.
	sessionRenewal = 24 * time.Hour
)

// Account is one person's part of the database.
type Account struct {
	Email string

	id    int64
	store *Store
}

// CreateAccount adds an account. The email address must be normalized. The
// first account takes over the pantry from before there were accounts, if any.
func (s *Store) CreateAccount(ctx context.Context, email, passwordHash string) (*Account, error) {
	a := &Account{Email: email, store: s}
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		err := tx.QueryRowContext(ctx, `
			INSERT INTO users (email, password_hash, created_at) VALUES (?, ?, ?)
			ON CONFLICT (email) DO NOTHING RETURNING id`, email, passwordHash, s.now().Unix()).Scan(&a.id)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrEmailTaken
		}
		if err != nil {
			return err
		}
		names, err := query(ctx, tx, func(rows *sql.Rows) (name string, err error) {
			return name, rows.Scan(&name)
		}, "DELETE FROM unclaimed_pantry RETURNING name")
		if err != nil {
			return err
		}
		for _, name := range names {
			if _, err := a.addToPantry(ctx, tx, name); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return a, nil
}

// AccountByEmail returns an account and its password hash, or ErrNotFound.
func (s *Store) AccountByEmail(ctx context.Context, email string) (*Account, string, error) {
	a := &Account{Email: email, store: s}
	var hash string
	err := s.db.QueryRowContext(ctx, "SELECT id, password_hash FROM users WHERE email = ?", email).Scan(&a.id, &hash)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, "", ErrNotFound
	}
	return a, hash, err
}

func hashToken(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}

// StartSession logs the account in. The token is the secret that proves it,
// and works until the returned time unless the session is renewed or ended.
func (a *Account) StartSession(ctx context.Context) (token string, expires time.Time, err error) {
	token = rand.Text()
	now := a.store.now()
	expires = now.Add(sessionLength)
	err = a.store.inTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "DELETE FROM sessions WHERE expires_at <= ?", now.Unix()); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "INSERT INTO sessions (token_hash, user_id, expires_at) VALUES (?, ?, ?)",
			hashToken(token), a.id, expires.Unix())
		return err
	})
	return token, expires, err
}

// Session returns the account a token belongs to, or ErrNotFound if the token
// is unknown or has expired. If the visit extended the session, renewed is the
// new expiry; otherwise it is zero.
func (s *Store) Session(ctx context.Context, token string) (a *Account, renewed time.Time, err error) {
	a = &Account{store: s}
	now := s.now()
	var expires int64
	err = s.db.QueryRowContext(ctx, `
		SELECT u.id, u.email, s.expires_at FROM sessions s JOIN users u ON u.id = s.user_id
		WHERE s.token_hash = ? AND s.expires_at > ?`, hashToken(token), now.Unix()).Scan(&a.id, &a.Email, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, time.Time{}, ErrNotFound
	}
	if err != nil {
		return nil, time.Time{}, err
	}
	if later := now.Add(sessionLength); later.Sub(time.Unix(expires, 0)) >= sessionRenewal {
		if _, err := s.db.ExecContext(ctx, "UPDATE sessions SET expires_at = ? WHERE token_hash = ?", later.Unix(), hashToken(token)); err != nil {
			return nil, time.Time{}, err
		}
		renewed = later
	}
	return a, renewed, nil
}

// EndSession logs a token out. Ending an unknown session is not an error.
func (s *Store) EndSession(ctx context.Context, token string) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM sessions WHERE token_hash = ?", hashToken(token))
	return err
}
