// Package store keeps accounts, pantries and recipes in SQLite.
//
// Everything that belongs to a person is reached through an Account, whose
// methods only ever touch that person's data.
package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite" // pure Go, so the app builds without a C compiler

	"github.com/daniellippross/curly-spork/internal/catalog"
	"github.com/daniellippross/curly-spork/internal/kitchen"
)

// ErrNotFound means there is no such thing, or it belongs to someone else.
var ErrNotFound = errors.New("not found")

// Store is the app's database.
type Store struct {
	db  *sql.DB
	now func() time.Time
}

// Open opens the database file, creating it and updating its schema if needed.
func Open(ctx context.Context, path string) (*Store, error) {
	pragmas := url.Values{
		"_pragma": {"foreign_keys(1)", "busy_timeout(5000)", "journal_mode(WAL)"},
		"_txlock": {"immediate"},
	}
	escaped := (&url.URL{Path: filepath.ToSlash(path)}).EscapedPath()
	db, err := sql.Open("sqlite", "file:"+escaped+"?"+pragmas.Encode())
	if err != nil {
		return nil, err
	}
	s := &Store{db: db, now: time.Now}
	if err := s.migrate(ctx); err != nil {
		db.Close()
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	return s, nil
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

func (s *Store) inTx(ctx context.Context, f func(*sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() // does nothing after a commit
	if err := f(tx); err != nil {
		return err
	}
	return tx.Commit()
}

// noUser stands for the catalog in place of an account's ID.
const noUser = 0

// Sync makes the shared ingredients and recipes match the catalog, then matches
// everyone's pantry and recipes to it again. That way a name that people had
// already typed starts to be recognized once the catalog knows it.
func (s *Store) Sync(ctx context.Context, c catalog.Catalog) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		// Ingredients that left the catalog are deleted while pantries and
		// recipes still refer to them. That is put right before the commit.
		if _, err := tx.ExecContext(ctx, "PRAGMA defer_foreign_keys = ON"); err != nil {
			return err
		}
		type use struct {
			userID       int64
			name         string
			ingredientID int64
			recipeID     string
			position     int
		}
		pantry, err := query(ctx, tx, func(rows *sql.Rows) (u use, err error) {
			return u, rows.Scan(&u.userID, &u.name, &u.ingredientID)
		}, "SELECT p.user_id, i.name, i.id FROM pantry p JOIN ingredients i ON i.id = p.ingredient_id")
		if err != nil {
			return err
		}
		lines, err := query(ctx, tx, func(rows *sql.Rows) (u use, err error) {
			return u, rows.Scan(&u.userID, &u.name, &u.ingredientID, &u.recipeID, &u.position)
		}, `SELECT r.user_id, ri.name, ri.ingredient_id, ri.recipe_id, ri.position
			FROM recipe_ingredients ri JOIN recipes r ON r.id = ri.recipe_id WHERE r.user_id IS NOT NULL`)
		if err != nil {
			return err
		}

		if err := syncIngredients(ctx, tx, c.Groups); err != nil {
			return err
		}
		if err := syncRecipes(ctx, tx, c.Recipes); err != nil {
			return err
		}

		for _, u := range pantry {
			id, err := resolve(ctx, tx, u.userID, u.name)
			if err != nil {
				return err
			}
			if id == u.ingredientID {
				continue
			}
			if _, err := tx.ExecContext(ctx, "DELETE FROM pantry WHERE user_id = ? AND ingredient_id = ?", u.userID, u.ingredientID); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, "INSERT OR IGNORE INTO pantry (user_id, ingredient_id) VALUES (?, ?)", u.userID, id); err != nil {
				return err
			}
		}
		for _, u := range lines {
			id, err := resolve(ctx, tx, u.userID, u.name)
			if err != nil {
				return err
			}
			if id == u.ingredientID {
				continue
			}
			if _, err := tx.ExecContext(ctx, "UPDATE recipe_ingredients SET ingredient_id = ? WHERE recipe_id = ? AND position = ?", id, u.recipeID, u.position); err != nil {
				return err
			}
		}
		_, err = tx.ExecContext(ctx, deleteUnusedCustom)
		return err
	})
}

func syncIngredients(ctx context.Context, tx *sql.Tx, groups []catalog.Group) error {
	if _, err := tx.ExecContext(ctx, "DELETE FROM ingredient_aliases"); err != nil {
		return err
	}
	ids := []int64{}
	for _, g := range groups {
		for _, in := range g.Ingredients {
			var id int64
			if err := tx.QueryRowContext(ctx, `
				INSERT INTO ingredients (key, name, category) VALUES (?, ?, ?)
				ON CONFLICT (ifnull(user_id, 0), key) DO UPDATE SET name = excluded.name, category = excluded.category
				RETURNING id`, kitchen.Key(in.Name), in.Name, g.Category).Scan(&id); err != nil {
				return fmt.Errorf("ingredient %q: %w", in.Name, err)
			}
			ids = append(ids, id)
			for _, alias := range in.Aliases {
				if _, err := tx.ExecContext(ctx, "INSERT INTO ingredient_aliases (key, name, ingredient_id) VALUES (?, ?, ?)",
					kitchen.Key(alias), alias, id); err != nil {
					return fmt.Errorf("alias %q: %w", alias, err)
				}
			}
		}
	}
	return deleteOthers(ctx, tx, "DELETE FROM ingredients WHERE user_id IS NULL AND id NOT IN (SELECT value FROM json_each(?))", ids)
}

func syncRecipes(ctx context.Context, tx *sql.Tx, recipes []catalog.Recipe) error {
	ids := []string{}
	for _, r := range recipes {
		draft, lines, err := r.Clean()
		if err == nil {
			err = saveRecipe(ctx, tx, noUser, r.ID, draft, lines)
		}
		if err != nil {
			return fmt.Errorf("recipe %q: %w", r.ID, err)
		}
		ids = append(ids, r.ID)
	}
	return deleteOthers(ctx, tx, "DELETE FROM recipes WHERE user_id IS NULL AND id NOT IN (SELECT value FROM json_each(?))", ids)
}

func deleteOthers[T any](ctx context.Context, tx *sql.Tx, statement string, keep []T) error {
	ids, err := json.Marshal(keep)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, statement, string(ids))
	return err
}

// deleteUnusedCustom forgets names people typed and no longer use anywhere, so
// that typos do not linger in their ingredient list.
const deleteUnusedCustom = `
	DELETE FROM ingredients WHERE user_id IS NOT NULL
		AND NOT EXISTS (SELECT 1 FROM pantry p WHERE p.ingredient_id = ingredients.id)
		AND NOT EXISTS (SELECT 1 FROM recipe_ingredients ri WHERE ri.ingredient_id = ingredients.id)`

// resolve finds the ingredient that a name means to a user: one from the
// catalog, else one of their own, which is created if need be.
func resolve(ctx context.Context, tx *sql.Tx, userID int64, name string) (int64, error) {
	keys := kitchen.LookupKeys(name)
	for _, key := range keys {
		var id int64
		err := tx.QueryRowContext(ctx, `
			SELECT id FROM ingredients WHERE ifnull(user_id, 0) = 0 AND key = ?1
			UNION ALL SELECT ingredient_id FROM ingredient_aliases WHERE key = ?1
			LIMIT 1`, key).Scan(&id)
		if !errors.Is(err, sql.ErrNoRows) {
			return id, err
		}
	}
	if userID == noUser {
		return 0, fmt.Errorf("%q is not in the catalog", name)
	}
	// The last key has no descriptions in it, so that "fresh figs" in a recipe
	// and "figs" in the pantry are the same thing.
	var id int64
	err := tx.QueryRowContext(ctx, `
		INSERT INTO ingredients (user_id, key, name, category) VALUES (?, ?, ?, ?)
		ON CONFLICT (ifnull(user_id, 0), key) DO UPDATE SET key = excluded.key
		RETURNING id`, userID, keys[len(keys)-1], name, kitchen.CategoryOther).Scan(&id)
	return id, err
}

type querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

func query[T any](ctx context.Context, db querier, scan func(*sql.Rows) (T, error), q string, args ...any) ([]T, error) {
	rows, err := db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []T{} // never nil, so that it encodes as [] and not null
	for rows.Next() {
		v, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
